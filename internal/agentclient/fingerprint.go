package agentclient

import (
	"bufio"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"io"
	"io/fs"
	"net/netip"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/agent/protocol"
)

// The state fingerprint (design C) records what can change on a host
// outside the panel: watched configuration files (hash, size and time
// only, never their content), listening ports, enabled and running
// services, the firewall rules (a hash and a count), containers, local
// accounts with their sudo rights and SSH key fingerprints, and scheduled
// jobs. It only reads, never opens shadow files or private keys, and runs
// at most every ten minutes. Each category goes to the panel as one
// inventory row whose value is a JSON object; the panel compares entries.

// FingerprintCategory is the inventory category of the state rows.
const FingerprintCategory = "state"

// FingerprintEvery is how often the state is read again.
const FingerprintEvery = 10 * time.Minute

// maxWatchedFiles bounds the configuration files hashed in one pass.
const maxWatchedFiles = 2000

// maxHashBytes: a larger file is recorded by size and time only.
const maxHashBytes = 16 << 20

// defaultWatch is the watch list; a directory is read to watchDepth.
var defaultWatch = []string{
	"/etc/nginx", "/etc/ssh/sshd_config", "/etc/ssh/sshd_config.d", "/etc/sudoers", "/etc/sudoers.d",
	"/etc/fstab", "/etc/hosts", "/etc/systemd/system/*.service",
	"/etc/mysql", "/etc/my.cnf", "/etc/my.cnf.d", "/etc/postgresql", "/var/lib/pgsql/data/postgresql.conf", "/var/lib/pgsql/data/pg_hba.conf",
	"/etc/redis", "/etc/redis.conf", "/etc/docker/daemon.json",
	"/opt/server-panel/compose/*/docker-compose.yml", "/opt/server-panel/compose/*/compose.yaml",
	"/etc/server-panel/compose/*/docker-compose.yml", "/etc/server-panel/compose/*/compose.yaml",
	"/opt/server-panel/apps/*/docker-compose.yml",
}

// watchListFile adds ("+/path") or drops ("-/path") watched paths on a host.
const watchListFile = "/etc/server-panel-agent/watch.list"

const watchDepth = 4

// counterPattern: packet and byte counters in firewall listings.
var counterPattern = regexp.MustCompile(`\[[0-9]+:[0-9]+\]|counter packets [0-9]+ bytes [0-9]+`)

// Fingerprinter reads the state below Root ("" is the real root) and runs
// commands through Run. Tests point both at fixtures.
type Fingerprinter struct {
	Root string
	Run  func(command string, args ...string) (string, error)
	// Open is how files are opened (tests record every path opened).
	Open func(name string) (io.ReadCloser, error)
	Now  func() time.Time

	mu    sync.Mutex
	at    time.Time
	items []protocol.InventoryItem
}

var defaultFingerprinter = &Fingerprinter{Run: runCommand}

func (f *Fingerprinter) local(name string) string {
	if f.Root == "" {
		return name
	}
	return filepath.Join(f.Root, filepath.FromSlash(name))
}

func (f *Fingerprinter) open(name string) (io.ReadCloser, error) {
	if f.Open != nil {
		return f.Open(f.local(name))
	}
	return os.Open(f.local(name))
}

func (f *Fingerprinter) read(name string, limit int64) string {
	if neverRead(name) {
		return ""
	}
	file, err := f.open(name)
	if err != nil {
		return ""
	}
	defer file.Close()
	body, _ := io.ReadAll(io.LimitReader(file, limit))
	return string(body)
}

func (f *Fingerprinter) run(command string, args ...string) string {
	if f.Run == nil {
		return ""
	}
	output, err := f.Run(command, args...)
	if err != nil {
		return ""
	}
	return output
}

func (f *Fingerprinter) now() time.Time {
	if f.Now != nil {
		return f.Now()
	}
	return time.Now()
}

// neverRead: secrets the fingerprint must not open, whatever the watch list
// says. Their presence may still be listed, never their content.
func neverRead(name string) bool {
	base := path.Base(name)
	lower := strings.ToLower(base)
	switch {
	case strings.Contains(lower, "shadow"), strings.HasPrefix(name, "/etc/ssl/private"), strings.Contains(name, "/private/"):
		return true
	case strings.HasSuffix(lower, ".key"), strings.HasSuffix(lower, "_key"), strings.HasPrefix(lower, "id_rsa"), strings.HasPrefix(lower, "id_ed25519"), strings.HasPrefix(lower, "id_ecdsa"), strings.HasPrefix(lower, "id_dsa"):
		return true
	case strings.HasSuffix(lower, ".pem"), strings.HasSuffix(lower, ".p12"), strings.HasSuffix(lower, ".pfx"), strings.Contains(lower, "secret"), strings.Contains(lower, "password"):
		return true
	}
	return false
}

// Items returns the state rows, read again when older than FingerprintEvery.
func (f *Fingerprinter) Items() []protocol.InventoryItem {
	f.mu.Lock()
	defer f.mu.Unlock()
	now := f.now()
	if f.items != nil && now.Sub(f.at) < FingerprintEvery {
		return f.items
	}
	state := map[string]map[string]string{
		"config":    f.configFiles(),
		"listen":    f.listening(),
		"unit":      f.units(),
		"firewall":  f.firewall(),
		"container": f.containers(),
		"account":   f.accounts(),
		"cron":      f.cronJobs(),
	}
	items := []protocol.InventoryItem{}
	for _, name := range []string{"config", "listen", "unit", "firewall", "container", "account", "cron"} {
		value, _ := json.Marshal(state[name])
		items = append(items, protocol.InventoryItem{Category: FingerprintCategory, Key: name, Value: string(value)})
	}
	// Who is logged in now: a hint for changes made outside the panel, not
	// itself a change.
	sessions, _ := json.Marshal(f.sessions())
	items = append(items, protocol.InventoryItem{Category: FingerprintCategory, Key: "sessions", Value: string(sessions)})
	items = append(items, protocol.InventoryItem{Category: FingerprintCategory, Key: "collected_at", Value: now.UTC().Format(time.RFC3339)})
	f.items, f.at = items, now
	return items
}

// watchList is the default list with the host's own additions and removals.
func (f *Fingerprinter) watchList() []string {
	list := append([]string{}, defaultWatch...)
	drop := map[string]bool{}
	scanner := bufio.NewScanner(strings.NewReader(f.read(watchListFile, 64<<10)))
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		switch {
		case strings.HasPrefix(line, "+/"):
			list = append(list, path.Clean(line[1:]))
		case strings.HasPrefix(line, "-/"):
			drop[path.Clean(line[1:])] = true
		}
	}
	out := []string{}
	for _, item := range list {
		if !drop[item] {
			out = append(out, item)
		}
	}
	return out
}

type watchedFile struct {
	name     string
	size     int64
	modified time.Time
}

// configFiles: "path" → "sha256 size mtime". Over the limit, the most
// recently modified files are kept and "_truncated" says how many were left out.
func (f *Fingerprinter) configFiles() map[string]string {
	files := map[string]watchedFile{}
	for _, pattern := range f.watchList() {
		matches := []string{pattern}
		if strings.ContainsAny(pattern, "*?[") {
			found, _ := filepath.Glob(f.local(pattern))
			matches = matches[:0]
			for _, match := range found {
				matches = append(matches, f.remote(match))
			}
		}
		for _, name := range matches {
			f.walk(name, 0, files)
		}
	}
	list := make([]watchedFile, 0, len(files))
	for _, file := range files {
		list = append(list, file)
	}
	sort.Slice(list, func(i, j int) bool {
		if !list[i].modified.Equal(list[j].modified) {
			return list[i].modified.After(list[j].modified)
		}
		return list[i].name < list[j].name
	})
	out := map[string]string{}
	if len(list) > maxWatchedFiles {
		out["_truncated"] = strconv.Itoa(len(list) - maxWatchedFiles)
		list = list[:maxWatchedFiles]
	}
	for _, file := range list {
		hash := "-"
		if file.size <= maxHashBytes {
			hash = f.hash(file.name)
		}
		out[file.name] = hash + " " + strconv.FormatInt(file.size, 10) + " " + file.modified.UTC().Format(time.RFC3339)
	}
	return out
}

func (f *Fingerprinter) remote(local string) string {
	if f.Root == "" {
		return local
	}
	relative, err := filepath.Rel(f.Root, local)
	if err != nil {
		return local
	}
	return "/" + filepath.ToSlash(relative)
}

func (f *Fingerprinter) walk(name string, depth int, files map[string]watchedFile) {
	if depth > watchDepth || len(files) > maxWatchedFiles*2 {
		return
	}
	info, err := os.Lstat(f.local(name))
	if err != nil || info.Mode()&fs.ModeSymlink != 0 {
		return
	}
	if info.IsDir() {
		entries, err := os.ReadDir(f.local(name))
		if err != nil {
			return
		}
		for _, entry := range entries {
			f.walk(path.Join(name, entry.Name()), depth+1, files)
		}
		return
	}
	if !info.Mode().IsRegular() || neverRead(name) {
		return
	}
	files[name] = watchedFile{name: name, size: info.Size(), modified: info.ModTime()}
}

func (f *Fingerprinter) hash(name string) string {
	if neverRead(name) {
		return "-"
	}
	file, err := f.open(name)
	if err != nil {
		return "-"
	}
	defer file.Close()
	sum := sha256.New()
	if _, err := io.Copy(sum, io.LimitReader(file, maxHashBytes)); err != nil {
		return "-"
	}
	return hex.EncodeToString(sum.Sum(nil))[:16]
}

// listening: "tcp:0.0.0.0:22" → process name. Ports in the ephemeral range
// that are bound by short-lived clients are left out.
func (f *Fingerprinter) listening() map[string]string {
	low, high := 32768, 60999
	if fields := strings.Fields(f.read("/proc/sys/net/ipv4/ip_local_port_range", 256)); len(fields) == 2 {
		low, _ = strconv.Atoi(fields[0])
		high, _ = strconv.Atoi(fields[1])
	}
	owners := f.socketOwners()
	out := map[string]string{}
	for _, source := range []struct{ file, proto string }{{"/proc/net/tcp", "tcp"}, {"/proc/net/tcp6", "tcp6"}, {"/proc/net/udp", "udp"}, {"/proc/net/udp6", "udp6"}} {
		lines := strings.Split(f.read(source.file, 4<<20), "\n")
		for _, line := range lines[min(1, len(lines)):] {
			fields := strings.Fields(line)
			if len(fields) < 10 {
				continue
			}
			tcp := strings.HasPrefix(source.proto, "tcp")
			// TCP: LISTEN only; UDP: unconnected sockets (state 07) bound to a port.
			if tcp && fields[3] != "0A" || !tcp && fields[3] != "07" {
				continue
			}
			address, port := decodeSocket(fields[1])
			if port == 0 || port >= low && port <= high {
				continue
			}
			key := strings.TrimSuffix(source.proto, "6") + ":" + address + ":" + strconv.Itoa(port)
			out[key] = owners[fields[9]]
		}
	}
	return out
}

// decodeSocket reads "0100007F:0016" (IPv4) or a 32-hex-digit IPv6 address.
func decodeSocket(value string) (string, int) {
	hexAddress, hexPort, ok := strings.Cut(value, ":")
	if !ok {
		return "", 0
	}
	port, err := strconv.ParseUint(hexPort, 16, 16)
	if err != nil {
		return "", 0
	}
	raw, err := hex.DecodeString(hexAddress)
	if err != nil {
		return "", 0
	}
	// /proc stores each 32-bit word in host (little-endian) order.
	for word := 0; word+4 <= len(raw); word += 4 {
		raw[word], raw[word+1], raw[word+2], raw[word+3] = raw[word+3], raw[word+2], raw[word+1], raw[word]
	}
	switch len(raw) {
	case 4:
		return strconv.Itoa(int(raw[0])) + "." + strconv.Itoa(int(raw[1])) + "." + strconv.Itoa(int(raw[2])) + "." + strconv.Itoa(int(raw[3])), int(port)
	case 16:
		var ip16 [16]byte
		copy(ip16[:], raw)
		addr := netip.AddrFrom16(ip16).Unmap()
		if addr.Is4() {
			return addr.String(), int(port)
		}
		return "[" + addr.String() + "]", int(port)
	}
	return "", 0
}

// socketOwners maps socket inodes to process names through /proc/*/fd.
func (f *Fingerprinter) socketOwners() map[string]string {
	out := map[string]string{}
	entries, err := os.ReadDir(f.local("/proc"))
	if err != nil {
		return out
	}
	for _, entry := range entries {
		pid := entry.Name()
		if _, err := strconv.Atoi(pid); err != nil {
			continue
		}
		name := strings.TrimSpace(f.read("/proc/"+pid+"/comm", 256))
		fds, err := os.ReadDir(f.local("/proc/" + pid + "/fd"))
		if err != nil {
			continue
		}
		for _, fd := range fds {
			target, err := os.Readlink(f.local("/proc/" + pid + "/fd/" + fd.Name()))
			if err == nil && strings.HasPrefix(target, "socket:[") {
				inode := strings.TrimSuffix(strings.TrimPrefix(target, "socket:["), "]")
				if _, seen := out[inode]; !seen {
					out[inode] = name
				}
			}
		}
	}
	return out
}

// isTransientSystemdUnit filters D-Bus on-demand OS units and panel's own
// temporary systemd-run units so normal churn does not spam the change timeline.
func isTransientSystemdUnit(name string) bool {
	switch name {
	case "systemd-hostnamed.service",
		"systemd-timedated.service",
		"systemd-fsckd.service",
		"systemd-localed.service",
		"systemd-logind.service",
		"systemd-udevd.service",
		"systemd-resolved.service",
		"phpsessionclean.service",
		"dpkg-db-backup.service",
		"logrotate.service",
		"man-db.service",
		"fstrim.service":
		return true
	}
	return strings.HasPrefix(name, "server-panel-agent-upgrade") ||
		strings.HasPrefix(name, "sp-market-") ||
		strings.HasPrefix(name, "sp-exec-") ||
		strings.HasPrefix(name, "systemd-tmpfiles-") ||
		strings.HasPrefix(name, "user@")
}

// units: service name → "enabled", "running" or "enabled running".
func (f *Fingerprinter) units() map[string]string {
	out := map[string]string{}
	add := func(name, state string) {
		if (!strings.HasSuffix(name, ".service") && !strings.HasSuffix(name, ".timer")) || isTransientSystemdUnit(name) {
			return
		}
		if strings.Contains(out[name], state) {
			return
		}
		out[name] = strings.TrimSpace(out[name] + " " + state)
	}
	for _, line := range strings.Split(f.run("systemctl", "list-unit-files", "--state=enabled", "--no-legend", "--plain", "--no-pager"), "\n") {
		if fields := strings.Fields(line); len(fields) > 0 {
			add(fields[0], "enabled")
		}
	}
	for _, line := range strings.Split(f.run("systemctl", "list-units", "--type=service", "--state=running", "--no-legend", "--plain", "--no-pager"), "\n") {
		if fields := strings.Fields(line); len(fields) > 0 {
			add(fields[0], "running")
		}
	}
	return out
}

// firewall: backend → "hash rules:N" of the normalized rule text (counters
// and comments dropped, so traffic does not count as a change).
func (f *Fingerprinter) firewall() map[string]string {
	out := map[string]string{}
	normalize := func(text string, keep func(string) bool) (string, int) {
		lines := []string{}
		for _, line := range strings.Split(text, "\n") {
			line = strings.TrimSpace(counterPattern.ReplaceAllString(line, ""))
			if line == "" || strings.HasPrefix(line, "#") || !keep(line) {
				continue
			}
			lines = append(lines, line)
		}
		sum := sha256.Sum256([]byte(strings.Join(lines, "\n")))
		return hex.EncodeToString(sum[:])[:16], len(lines)
	}
	if text := f.run("nft", "list", "ruleset"); strings.TrimSpace(text) != "" {
		hash, count := normalize(text, func(line string) bool {
			return line != "}" && !strings.HasPrefix(line, "table ") && !strings.HasPrefix(line, "chain ")
		})
		out["nftables"] = hash + " rules:" + strconv.Itoa(count)
	}
	if text := f.run("iptables-save"); strings.TrimSpace(text) != "" {
		hash, count := normalize(text, func(line string) bool { return strings.HasPrefix(line, "-A ") })
		out["iptables"] = hash + " rules:" + strconv.Itoa(count)
	}
	if text := f.run("firewall-cmd", "--list-all-zones"); strings.TrimSpace(text) != "" {
		hash, count := normalize(text, func(string) bool { return true })
		out["firewalld"] = hash + " rules:" + strconv.Itoa(count)
	}
	if text := f.run("ufw", "status"); strings.Contains(text, "Status: active") {
		hash, count := normalize(text, func(line string) bool {
			return !strings.HasPrefix(line, "Status:") && !strings.HasPrefix(line, "To ") && !strings.HasPrefix(line, "--")
		})
		out["ufw"] = hash + " rules:" + strconv.Itoa(count)
	}
	return out
}

// containers: name → "image ports".
func (f *Fingerprinter) containers() map[string]string {
	out := map[string]string{}
	for _, line := range strings.Split(f.run("docker", "ps", "--format", "{{.Names}}|{{.Image}}|{{.Ports}}"), "\n") {
		parts := strings.SplitN(strings.TrimSpace(line), "|", 3)
		if len(parts) < 2 || parts[0] == "" {
			continue
		}
		value := parts[1]
		if len(parts) == 3 && parts[2] != "" {
			value += " " + parts[2]
		}
		out[parts[0]] = value
	}
	return out
}

// accounts: "user:name" → "uid shell"; "sudo:name" → group; "key:name:SHA256:…"
// → key type. Login accounts only (uid 0 or a regular uid with a shell).
func (f *Fingerprinter) accounts() map[string]string {
	out := map[string]string{}
	homes := map[string]string{}
	scanner := bufio.NewScanner(strings.NewReader(f.read("/etc/passwd", 4<<20)))
	for scanner.Scan() {
		fields := strings.Split(scanner.Text(), ":")
		if len(fields) < 7 {
			continue
		}
		uid, err := strconv.Atoi(fields[2])
		shell := fields[6]
		if err != nil || uid != 0 && uid < 1000 || strings.HasSuffix(shell, "nologin") || strings.HasSuffix(shell, "/false") {
			continue
		}
		out["user:"+fields[0]] = fields[2] + " " + shell
		homes[fields[0]] = fields[5]
	}
	scanner = bufio.NewScanner(strings.NewReader(f.read("/etc/group", 4<<20)))
	for scanner.Scan() {
		fields := strings.Split(scanner.Text(), ":")
		if len(fields) < 4 || fields[0] != "sudo" && fields[0] != "wheel" && fields[0] != "admin" {
			continue
		}
		for _, member := range strings.Split(fields[3], ",") {
			if member = strings.TrimSpace(member); member != "" {
				out["sudo:"+member] = fields[0]
			}
		}
	}
	for user, home := range homes {
		if home == "" || home == "/" {
			continue
		}
		for _, file := range []string{"authorized_keys", "authorized_keys2"} {
			for _, line := range strings.Split(f.read(path.Join(home, ".ssh", file), 1<<20), "\n") {
				keyType, fingerprint := publicKeyFingerprint(line)
				if fingerprint != "" {
					out["key:"+user+":"+fingerprint] = keyType
				}
			}
		}
	}
	return out
}

// publicKeyFingerprint is OpenSSH's "SHA256:…" of an authorized_keys line
// (options before the key type are allowed). Comments are not kept.
func publicKeyFingerprint(line string) (string, string) {
	line = strings.TrimSpace(line)
	if line == "" || strings.HasPrefix(line, "#") {
		return "", ""
	}
	fields := strings.Fields(line)
	for index := 0; index+1 < len(fields); index++ {
		if strings.HasPrefix(fields[index], "ssh-") || strings.HasPrefix(fields[index], "ecdsa-") || strings.HasPrefix(fields[index], "sk-") {
			blob, err := base64.StdEncoding.DecodeString(fields[index+1])
			if err != nil {
				return "", ""
			}
			sum := sha256.Sum256(blob)
			return fields[index], "SHA256:" + strings.TrimRight(base64.StdEncoding.EncodeToString(sum[:]), "=")
		}
	}
	return "", ""
}

// cronJobs: crontab file → hash.
func (f *Fingerprinter) cronJobs() map[string]string {
	out := map[string]string{}
	names := []string{"/etc/crontab"}
	for _, dir := range []string{"/etc/cron.d", "/var/spool/cron", "/var/spool/cron/crontabs"} {
		entries, err := os.ReadDir(f.local(dir))
		if err != nil {
			continue
		}
		for _, entry := range entries {
			if !entry.IsDir() {
				names = append(names, path.Join(dir, entry.Name()))
			}
		}
	}
	for _, name := range names {
		if info, err := os.Lstat(f.local(name)); err == nil && info.Mode().IsRegular() {
			out[name] = f.hash(name)
		}
	}
	return out
}

// sessions: who is logged in and from where (a hint only).
func (f *Fingerprinter) sessions() []string {
	out := []string{}
	for _, line := range strings.Split(f.run("who"), "\n") {
		fields := strings.Fields(line)
		if len(fields) == 0 {
			continue
		}
		from := ""
		if last := fields[len(fields)-1]; strings.HasPrefix(last, "(") {
			from = strings.Trim(last, "()")
		}
		entry := fields[0]
		if from != "" {
			entry += "@" + from
		}
		out = append(out, entry)
		if len(out) == 20 {
			break
		}
	}
	return out
}
