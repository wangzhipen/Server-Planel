//go:build windows

package main

import (
	"archive/zip"
	"bytes"
	"encoding/binary"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"net/http"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"unicode/utf16"

	"golang.org/x/sys/windows/registry"
)

// Bringing hosts over from other SSH tools (plan C6): this computer's
// OpenSSH config, PuTTY's saved sessions and Xshell's sessions, or an Xshell
// export (.xts / .xsh). Only the name, address, port and folder of each
// session are read: never a user name, key, password or anything else, and
// nothing is sent anywhere. The panel's import dialog shows them for review
// before adding any.

// importedHost is one session found, in the shape the import dialog takes.
type importedHost struct {
	Name    string `json:"name"`
	Address string `json:"address"`
	Port    int    `json:"port"`
	Group   string `json:"group,omitempty"`
}

const maxImportFile = 5 << 20

// parseSSHConfig reads Host blocks without wildcards: the first alias is
// the name, HostName (or the alias) the address.
func parseSSHConfig(text string) []importedHost {
	var hosts []importedHost
	var current *importedHost
	flush := func() {
		if current != nil {
			hosts = append(hosts, *current)
		}
		current = nil
	}
	for _, raw := range strings.Split(text, "\n") {
		line := strings.TrimSpace(raw)
		if index := strings.Index(line, "#"); index >= 0 {
			line = strings.TrimSpace(line[:index])
		}
		if line == "" {
			continue
		}
		keyword, value, _ := strings.Cut(strings.Replace(line, "=", " ", 1), " ")
		keyword = strings.ToLower(strings.TrimSpace(keyword))
		value = strings.Trim(strings.TrimSpace(value), `"`)
		switch keyword {
		case "host":
			flush()
			for _, alias := range strings.Fields(value) {
				if !strings.ContainsAny(alias, "*?!") {
					current = &importedHost{Name: alias, Address: alias, Port: 22}
					break
				}
			}
		case "match":
			flush()
		case "hostname":
			if current != nil {
				current.Address = value
			}
		case "port":
			if current != nil {
				current.Port, _ = strconv.Atoi(value)
			}
		}
	}
	flush()
	return hosts
}

func sshConfigHosts() ([]importedHost, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return nil, err
	}
	data, err := readLimited(filepath.Join(home, ".ssh", "config"))
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return []importedHost{}, nil
		}
		return nil, err
	}
	return parseSSHConfig(string(data)), nil
}

// puttySessions are PuTTY's saved SSH sessions, from the registry.
func puttySessions() ([]importedHost, error) {
	root, err := registry.OpenKey(registry.CURRENT_USER, `Software\SimonTatham\PuTTY\Sessions`, registry.ENUMERATE_SUB_KEYS|registry.QUERY_VALUE)
	if err != nil {
		if errors.Is(err, registry.ErrNotExist) {
			return []importedHost{}, nil
		}
		return nil, err
	}
	defer root.Close()
	names, err := root.ReadSubKeyNames(-1)
	if err != nil {
		return nil, err
	}
	hosts := []importedHost{}
	for _, encoded := range names {
		key, err := registry.OpenKey(root, encoded, registry.QUERY_VALUE)
		if err != nil {
			continue
		}
		address, _, _ := key.GetStringValue("HostName")
		protocol, _, _ := key.GetStringValue("Protocol")
		port, _, _ := key.GetIntegerValue("PortNumber")
		key.Close()
		if host, ok := puttyHost(encoded, address, protocol, port); ok {
			hosts = append(hosts, host)
		}
	}
	return hosts, nil
}

// puttyHost turns one saved session into a host; session names are stored
// percent-encoded, and "user@host" addresses keep only the host.
func puttyHost(encodedName, address, protocol string, port uint64) (importedHost, bool) {
	name, err := url.PathUnescape(encodedName)
	if err != nil {
		name = encodedName
	}
	if _, after, found := strings.Cut(address, "@"); found {
		address = after
	}
	address = strings.TrimSpace(address)
	if address == "" || (protocol != "" && !strings.EqualFold(protocol, "ssh")) || name == "Default Settings" {
		return importedHost{}, false
	}
	if port == 0 || port > 65535 {
		port = 22
	}
	return importedHost{Name: name, Address: address, Port: int(port)}, true
}

// parseXsh reads one Xshell session file (an INI file, usually UTF-16).
func parseXsh(data []byte, name, group string) (importedHost, bool) {
	text := decodeText(data)
	section := ""
	host := importedHost{Name: strings.TrimSuffix(name, filepath.Ext(name)), Port: 22, Group: group}
	protocol := ""
	for _, raw := range strings.Split(text, "\n") {
		line := strings.TrimSpace(raw)
		if strings.HasPrefix(line, "[") && strings.HasSuffix(line, "]") {
			section = strings.ToUpper(strings.Trim(line, "[]"))
			continue
		}
		if section != "CONNECTION" {
			continue
		}
		key, value, found := strings.Cut(line, "=")
		if !found {
			continue
		}
		switch strings.ToLower(strings.TrimSpace(key)) {
		case "host":
			host.Address = strings.TrimSpace(value)
		case "port":
			if port, err := strconv.Atoi(strings.TrimSpace(value)); err == nil && port > 0 && port <= 65535 {
				host.Port = port
			}
		case "protocol":
			protocol = strings.TrimSpace(value)
		}
	}
	if host.Address == "" || (protocol != "" && !strings.EqualFold(protocol, "ssh")) {
		return importedHost{}, false
	}
	return host, true
}

// decodeText reads UTF-16 (with its byte-order mark) or UTF-8.
func decodeText(data []byte) string {
	if len(data) >= 2 && data[0] == 0xFF && data[1] == 0xFE {
		units := make([]uint16, (len(data)-2)/2)
		for index := range units {
			units[index] = binary.LittleEndian.Uint16(data[2+index*2:])
		}
		return strings.ReplaceAll(string(utf16.Decode(units)), "\r", "")
	}
	return strings.ReplaceAll(strings.TrimPrefix(string(data), "\uFEFF"), "\r", "")
}

// parseXts reads an Xshell export: a zip of .xsh files, in folders.
func parseXts(data []byte) ([]importedHost, error) {
	archive, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		return nil, errors.New("not an Xshell export (.xts)")
	}
	hosts := []importedHost{}
	for _, file := range archive.File {
		if !strings.EqualFold(path.Ext(file.Name), ".xsh") || file.UncompressedSize64 > 1<<20 {
			continue
		}
		reader, err := file.Open()
		if err != nil {
			continue
		}
		raw, err := io.ReadAll(io.LimitReader(reader, 1<<20))
		reader.Close()
		if err != nil {
			continue
		}
		group := strings.Trim(path.Dir(strings.ReplaceAll(file.Name, `\`, "/")), "./")
		if host, ok := parseXsh(raw, path.Base(file.Name), group); ok {
			hosts = append(hosts, host)
		}
	}
	return hosts, nil
}

// xshellSessions are the sessions of an Xshell installed here, under
// Documents\NetSarang Computer\<version>\Xshell\Sessions.
func xshellSessions() ([]importedHost, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return nil, err
	}
	roots, _ := filepath.Glob(filepath.Join(home, "Documents", "NetSarang Computer", "*", "Xshell", "Sessions"))
	hosts := []importedHost{}
	for _, root := range roots {
		_ = filepath.WalkDir(root, func(file string, entry fs.DirEntry, err error) error {
			if err != nil || entry.IsDir() || !strings.EqualFold(filepath.Ext(file), ".xsh") {
				return nil
			}
			data, err := readLimited(file)
			if err != nil {
				return nil
			}
			group, _ := filepath.Rel(root, filepath.Dir(file))
			if group == "." {
				group = ""
			}
			if host, ok := parseXsh(data, filepath.Base(file), filepath.ToSlash(group)); ok {
				hosts = append(hosts, host)
			}
			return nil
		})
	}
	return hosts, nil
}

func readLimited(file string) ([]byte, error) {
	handle, err := os.Open(file)
	if err != nil {
		return nil, err
	}
	defer handle.Close()
	return io.ReadAll(io.LimitReader(handle, maxImportFile))
}

// serveHostImport answers GET /__local/import?source=ssh|putty|xshell and
// POST /__local/import?source=xts (the export file as the body).
func (g *Gateway) serveHostImport(writer http.ResponseWriter, request *http.Request) {
	source := request.URL.Query().Get("source")
	var hosts []importedHost
	var err error
	switch {
	case request.Method == http.MethodGet && source == "ssh":
		hosts, err = sshConfigHosts()
	case request.Method == http.MethodGet && source == "putty":
		hosts, err = puttySessions()
	case request.Method == http.MethodGet && source == "xshell":
		hosts, err = xshellSessions()
	case request.Method == http.MethodPost && source == "xts":
		var data []byte
		data, err = io.ReadAll(io.LimitReader(request.Body, maxImportFile+1))
		if err == nil && len(data) > maxImportFile {
			err = errors.New("the file is larger than 5 MB")
		}
		if err == nil {
			if bytes.HasPrefix(data, []byte("PK")) {
				hosts, err = parseXts(data)
			} else if host, ok := parseXsh(data, request.URL.Query().Get("name"), ""); ok {
				hosts = []importedHost{host}
			} else {
				err = errors.New("no SSH session in that file")
			}
		}
	default:
		http.Error(writer, "unknown import", http.StatusBadRequest)
		return
	}
	writer.Header().Set("Content-Type", "application/json")
	writer.Header().Set("Cache-Control", "no-store")
	if err != nil {
		writer.WriteHeader(http.StatusUnprocessableEntity)
		_ = json.NewEncoder(writer).Encode(map[string]string{"error": err.Error()})
		return
	}
	sort.SliceStable(hosts, func(a, b int) bool { return hosts[a].Group < hosts[b].Group })
	if hosts == nil {
		hosts = []importedHost{}
	}
	_ = json.NewEncoder(writer).Encode(map[string]any{"hosts": hosts})
}
