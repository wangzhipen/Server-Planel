package diagnostics

import (
	"archive/zip"
	"encoding/json"
	"io"
	"regexp"
	"sort"
	"strings"
	"time"
)

// A diagnostics bundle is a zip an administrator can hand to someone helping
// them: the self-check, the panel's recent log, hosts and Agents, releases
// and recent failures. Every file goes through Redact first, so passwords,
// tokens, keys and (optionally) addresses do not leave the panel.

type BundleInput struct {
	Report SelfReport
	Logs   []string
	// Sections become <name>.json files.
	Sections      map[string]any
	MaskAddresses bool
	Now           time.Time
}

var (
	privateKeyBlock = regexp.MustCompile(`(?s)-----BEGIN [A-Z0-9 ]*PRIVATE KEY-----.*?-----END [A-Z0-9 ]*PRIVATE KEY-----`)
	secretField     = regexp.MustCompile(`(?i)((?:password|passwd|pwd|passphrase|secret|token|api[_-]?key|access[_-]?key|secret[_-]?key|private[_-]?key|credential|authorization|cookie|session[_-]?id)[A-Za-z_-]*)(\\?["']?\s*[:=]\s*\\?["']?)([^\s"'\\,;&}]+)`)
	bearerToken     = regexp.MustCompile(`(?i)\b(bearer|basic)\s+[A-Za-z0-9._~+/=-]{8,}`)
	urlUserInfo     = regexp.MustCompile(`://[^/\s:@"']+:[^/\s@"']+@`)
	jwtToken        = regexp.MustCompile(`\beyJ[A-Za-z0-9_-]{8,}\.[A-Za-z0-9_-]{8,}\.[A-Za-z0-9_-]{8,}`)
	ipv4Address     = regexp.MustCompile(`\b(\d{1,3})\.(\d{1,3})\.(\d{1,3})\.(\d{1,3})\b`)
	emailAddress    = regexp.MustCompile(`\b[A-Za-z0-9._%+-]+@([A-Za-z0-9-]+\.)+[A-Za-z]{2,}\b`)
)

// Redact removes secrets from text. With maskAddresses it also hides the
// last two parts of IPv4 addresses (loopback and private ranges stay) and
// the names of e-mail addresses.
func Redact(text string, maskAddresses bool) string {
	text = privateKeyBlock.ReplaceAllString(text, "[private key removed]")
	text = urlUserInfo.ReplaceAllString(text, "://***@")
	text = bearerToken.ReplaceAllString(text, "$1 ***")
	text = jwtToken.ReplaceAllString(text, "***")
	text = secretField.ReplaceAllString(text, "$1$2***")
	if maskAddresses {
		text = ipv4Address.ReplaceAllStringFunc(text, func(address string) string {
			parts := ipv4Address.FindStringSubmatch(address)
			switch {
			case parts[1] == "127", parts[1] == "10", address == "0.0.0.0",
				parts[1] == "192" && parts[2] == "168",
				parts[1] == "172" && len(parts[2]) == 2 && parts[2] >= "16" && parts[2] <= "31":
				return address
			}
			return parts[1] + "." + parts[2] + ".x.x"
		})
		text = emailAddress.ReplaceAllStringFunc(text, func(address string) string {
			return "***" + address[strings.Index(address, "@"):]
		})
	}
	return text
}

// WriteBundle writes the zip.
func WriteBundle(w io.Writer, in BundleInput) error {
	now := in.Now
	if now.IsZero() {
		now = time.Now()
	}
	archive := zip.NewWriter(w)
	add := func(name, content string) error {
		header := &zip.FileHeader{Name: name, Method: zip.Deflate, Modified: now}
		file, err := archive.CreateHeader(header)
		if err != nil {
			return err
		}
		_, err = io.WriteString(file, Redact(content, in.MaskAddresses))
		return err
	}
	readme := "Server Panel diagnostics bundle\n" +
		"Created: " + now.UTC().Format(time.RFC3339) + "\n" +
		"Version: " + in.Report.Version + "\n" +
		"Passwords, tokens, keys and credentials in these files were replaced with ***."
	if in.MaskAddresses {
		readme += " Public IPv4 addresses show only their first two parts, and e-mail names are hidden."
	}
	if err := add("README.txt", readme+"\n"); err != nil {
		return err
	}
	if err := addJSON(add, "self-check.json", in.Report); err != nil {
		return err
	}
	if err := add("panel-log.txt", strings.Join(in.Logs, "\n")+"\n"); err != nil {
		return err
	}
	names := make([]string, 0, len(in.Sections))
	for name := range in.Sections {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		if err := addJSON(add, name+".json", in.Sections[name]); err != nil {
			return err
		}
	}
	return archive.Close()
}

func addJSON(add func(string, string) error, name string, value any) error {
	data, err := json.MarshalIndent(value, "", "  ")
	if err != nil {
		data = []byte(`{"error": "` + strings.ReplaceAll(err.Error(), `"`, `'`) + `"}`)
	}
	return add(name, string(data)+"\n")
}
