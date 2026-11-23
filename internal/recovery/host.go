package recovery

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"path"
	"strconv"
	"strings"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/hosts"
	"github.com/dapenginfo/server-panel-v4/internal/shellquote"
)

// Host-side helpers: snapshots of config paths kept in the panel, archives
// kept on the host, manifests to verify a restore, and moving content
// back in place or beside the original.

var quote = shellquote.Quote

// HostDir holds archives (volumes) on each host.
const HostDir = "/var/lib/server-panel/recovery"

// MaxSnapshot is the largest config snapshot kept in the panel.
const MaxSnapshot = 4 << 20

const (
	chunkOut = 180 << 10 // base64 read back per command (output is capped at 256 KiB)
	chunkIn  = 120 << 10 // base64 sent per command
)

func (s *Service) run(ctx context.Context, user hosts.User, hostID, command string, timeout time.Duration) (string, error) {
	if s.Exec == nil {
		return "", ErrUnavailable
	}
	result, err := s.Exec(ctx, user, hostID, command, timeout)
	if err != nil {
		return result.Output, err
	}
	if result.TimedOut {
		return result.Output, errors.New("timed out")
	}
	if result.ExitCode != 0 {
		return result.Output, fmt.Errorf("%s (exit %d)", lastLine(result.Output), result.ExitCode)
	}
	return result.Output, nil
}

func lastLine(output string) string {
	lines := strings.Split(strings.TrimSpace(output), "\n")
	line := strings.TrimSpace(lines[len(lines)-1])
	if line == "" {
		return "command failed"
	}
	if len(line) > 300 {
		line = line[:300]
	}
	return line
}

// relPaths turns absolute paths into tar members relative to /.
func relPaths(paths []string) ([]string, error) {
	out := []string{}
	for _, raw := range paths {
		clean := path.Clean(raw)
		if !strings.HasPrefix(raw, "/") || clean == "/" || strings.ContainsAny(raw, "\x00\r\n") {
			return nil, fmt.Errorf("%w: path %q", ErrInvalid, raw)
		}
		out = append(out, strings.TrimPrefix(clean, "/"))
	}
	return out, nil
}

// manifestScript prints "SPMANIFEST <files> <bytes> <hash>" for the members
// (relative to dir): the hash covers every file's name and content, or only
// names and sizes above hashLimit bytes.
func manifestScript(dir string, members []string) string {
	list := make([]string, len(members))
	for i, member := range members {
		list[i] = quote(member)
	}
	return `( cd ` + quote(dir) + ` 2>/dev/null || exit 0; M=$(for m in ` + strings.Join(list, " ") + `; do if [ -e "$m" ] || [ -L "$m" ]; then echo "$m"; fi; done); ` +
		`[ -n "$M" ] || { echo "SPMANIFEST 0 0 -"; exit 0; }; ` +
		`B=$(printf '%s\n' "$M" | while IFS= read -r m; do find "$m" -type f -printf '%s\n' 2>/dev/null; done | awk '{s+=$1} END {print s+0}'); ` +
		`N=$(printf '%s\n' "$M" | while IFS= read -r m; do find "$m" -type f 2>/dev/null; done | wc -l); ` +
		`if [ "$B" -le 536870912 ]; then H=$(printf '%s\n' "$M" | while IFS= read -r m; do find "$m" -type f -print0 2>/dev/null; done | sort -z | xargs -0 -r sha256sum | sha256sum | cut -c1-64); ` +
		`else H=L$(printf '%s\n' "$M" | while IFS= read -r m; do find "$m" -type f -printf '%p %s\n' 2>/dev/null; done | sort | sha256sum | cut -c1-63); fi; ` +
		`echo "SPMANIFEST $N $B $H" )`
}

func parseManifest(output string) (Manifest, bool) {
	for _, line := range strings.Split(output, "\n") {
		fields := strings.Fields(strings.TrimSpace(line))
		if len(fields) == 4 && fields[0] == "SPMANIFEST" {
			files, _ := strconv.Atoi(fields[1])
			size, _ := strconv.ParseInt(fields[2], 10, 64)
			hash := fields[3]
			if hash == "-" {
				hash = ""
			}
			return Manifest{Files: files, Bytes: size, Hash: hash}, true
		}
	}
	return Manifest{}, false
}

// verify compares a manifest taken after a restore with the point's.
func verify(want, got Manifest) (bool, string) {
	detail := fmt.Sprintf("%d files, %d bytes", got.Files, got.Bytes)
	if want.Files != got.Files || want.Bytes != got.Bytes {
		return false, fmt.Sprintf("expected %d files, %d bytes; found %s", want.Files, want.Bytes, detail)
	}
	if want.Hash != "" && want.Hash != got.Hash {
		return false, detail + "; content hash differs"
	}
	if want.Hash != "" {
		detail += ", hash matches"
	}
	return true, detail
}

// SnapshotPaths keeps the existing paths of a host in the panel: a tar.gz
// of them (read back in chunks) with their manifest. Missing paths are
// skipped; none existing is an error.
func (s *Service) SnapshotPaths(ctx context.Context, user hosts.User, hostID string, paths []string) (Taken, error) {
	members, err := relPaths(paths)
	if err != nil {
		return Taken{}, err
	}
	list := make([]string, len(members))
	for i, member := range members {
		list[i] = quote(member)
	}
	work := "/var/tmp/sp-recovery-" + newID() + ".tgz"
	script := `set -e; cd /; set --; for m in ` + strings.Join(list, " ") + `; do if [ -e "$m" ] || [ -L "$m" ]; then set -- "$@" "$m"; fi; done; ` +
		`[ "$#" -gt 0 ] || { echo 'nothing to keep: none of the paths exists' >&2; exit 3; }; ` +
		`S=$(du -scb -- "$@" 2>/dev/null | tail -n1 | cut -f1); if [ "${S:-0}" -gt ` + strconv.Itoa(MaxSnapshot*4) + ` ]; then echo "too large for a config snapshot ($S bytes)" >&2; exit 4; fi; ` +
		`umask 077; tar -czf ` + quote(work) + ` -- "$@"; echo "SPSIZE $(stat -c %s ` + quote(work) + `)"; ` + manifestScript("/", members)
	output, err := s.run(ctx, user, hostID, script, 2*time.Minute)
	defer func() {
		_, _ = s.run(context.WithoutCancel(ctx), user, hostID, "rm -f -- "+quote(work), 30*time.Second)
	}()
	if err != nil {
		if strings.Contains(output, "nothing to keep") {
			return Taken{}, ErrNothing
		}
		return Taken{}, err
	}
	size := int64(0)
	for _, line := range strings.Split(output, "\n") {
		if value, ok := strings.CutPrefix(strings.TrimSpace(line), "SPSIZE "); ok {
			size, _ = strconv.ParseInt(value, 10, 64)
		}
	}
	if size <= 0 || size > MaxSnapshot {
		return Taken{}, fmt.Errorf("the snapshot is %d bytes; at most %d MB is kept in the panel", size, MaxSnapshot>>20)
	}
	manifest, _ := parseManifest(output)
	data, err := s.download(ctx, user, hostID, work, size)
	if err != nil {
		return Taken{}, err
	}
	return Taken{Payload: data, Size: int64(len(data)), Manifest: manifest, Meta: map[string]string{"paths": strings.Join(paths, "\n")}}, nil
}

// download reads a host file of size bytes back in base64 chunks.
func (s *Service) download(ctx context.Context, user hosts.User, hostID, file string, size int64) ([]byte, error) {
	encodedSize := (size + 2) / 3 * 4
	var encoded strings.Builder
	for start := int64(1); start <= encodedSize; start += chunkOut {
		end := min(start+chunkOut-1, encodedSize)
		output, err := s.run(ctx, user, hostID, fmt.Sprintf("base64 -w0 -- %s | cut -c %d-%d", quote(file), start, end), time.Minute)
		if err != nil {
			return nil, err
		}
		encoded.WriteString(strings.TrimSpace(output))
	}
	data, err := base64.StdEncoding.DecodeString(encoded.String())
	if err != nil || int64(len(data)) != size {
		return nil, errors.New("the snapshot could not be read back from the host")
	}
	return data, nil
}

// upload writes data to a new root-only file on the host and returns its
// path; the caller removes it.
func (s *Service) upload(ctx context.Context, user hosts.User, hostID string, data []byte) (string, error) {
	file := "/var/tmp/sp-restore-" + newID() + ".bin"
	encoded := base64.StdEncoding.EncodeToString(data)
	if _, err := s.run(ctx, user, hostID, "umask 077; : > "+quote(file), 30*time.Second); err != nil {
		return "", err
	}
	for start := 0; start < len(encoded); start += chunkIn {
		end := min(start+chunkIn, len(encoded))
		if _, err := s.run(ctx, user, hostID, "printf '%s' '"+encoded[start:end]+"' | base64 -d >> "+quote(file), time.Minute); err != nil {
			_, _ = s.run(context.WithoutCancel(ctx), user, hostID, "rm -f -- "+quote(file), 30*time.Second)
			return "", err
		}
	}
	return file, nil
}

func stampSuffix(at time.Time) string { return at.UTC().Format("20060102-150405") }

// placeScript moves each member from dir (an extracted copy) to its place:
// in place when nothing is there; otherwise beside it (side, auto) or over
// it with what was there kept as <path>.before-restore-<time> (overwrite).
// It prints "SPPLACED <target>" and "SPASIDE <path> <kept>".
func placeScript(dir string, members []string, mode, suffix string) string {
	var b strings.Builder
	for _, member := range members {
		src, dst := quote(dir+"/"+member), quote("/"+member)
		b.WriteString(`if [ -e ` + src + ` ] || [ -L ` + src + ` ]; then if [ -e ` + dst + ` ] || [ -L ` + dst + ` ]; then `)
		if mode == ModeOverwrite {
			aside := quote("/" + member + ".before-restore-" + suffix)
			b.WriteString(`mv -- ` + dst + ` ` + aside + ` && mv -- ` + src + ` ` + dst + ` && printf 'SPASIDE %s\t%s\n' ` + dst + ` ` + aside + ` && printf 'SPPLACED %s\n' ` + dst + `; `)
		} else {
			side := quote("/" + member + ".restored-" + suffix)
			b.WriteString(`mv -- ` + src + ` ` + side + ` && printf 'SPPLACED %s\n' ` + side + `; `)
		}
		b.WriteString(`else mkdir -p -- "$(dirname -- ` + dst + `)" && mv -- ` + src + ` ` + dst + ` && printf 'SPPLACED %s\n' ` + dst + `; fi; fi; `)
	}
	return b.String()
}

func placed(output string) (targets, aside []string) {
	for _, line := range strings.Split(output, "\n") {
		line = strings.TrimSpace(line)
		if value, ok := strings.CutPrefix(line, "SPPLACED "); ok {
			targets = append(targets, value)
		}
		if value, ok := strings.CutPrefix(line, "SPASIDE "); ok {
			aside = append(aside, value)
		}
	}
	return targets, aside
}

// afterScript reloads what uses the restored files; a failed check puts
// the overwritten files back (the caller reverts).
func afterScript(after string) string {
	switch after {
	case "nginx":
		return `if command -v nginx >/dev/null 2>&1; then nginx -t 2>&1 | tail -n 3 && systemctl reload nginx 2>&1 | tail -n 3; fi`
	case "systemd":
		return `command -v systemctl >/dev/null 2>&1 && systemctl daemon-reload`
	}
	return ""
}

// PathsHandler restores config snapshots kept in the panel (websites,
// Nginx config, service units, system cron files). Meta: "paths" (one per
// line), "after" ("nginx", "systemd"), "service" (watched by the trial).
type PathsHandler struct{ Service *Service }

func (h PathsHandler) members(point Point) ([]string, error) {
	paths := strings.Split(strings.TrimSpace(point.Meta["paths"]), "\n")
	return relPaths(paths)
}

func (h PathsHandler) Preview(ctx context.Context, user hosts.User, point Point, payload []byte) (Preview, error) {
	members, err := h.members(point)
	if err != nil {
		return Preview{}, err
	}
	if len(payload) == 0 {
		return Preview{}, ErrGone
	}
	file, err := h.Service.upload(ctx, user, point.HostID, payload)
	if err != nil {
		return Preview{}, err
	}
	dir := "/var/tmp/sp-preview-" + newID()
	defer func() {
		_, _ = h.Service.run(context.WithoutCancel(ctx), user, point.HostID, "rm -rf -- "+quote(dir)+" "+quote(file), 30*time.Second)
	}()
	var script strings.Builder
	script.WriteString("set -e; umask 077; mkdir -p -- " + quote(dir) + "; tar -xzf " + quote(file) + " -C " + quote(dir) + "; set +e; ")
	for _, member := range members {
		src, dst := quote(dir+"/"+member), quote("/"+member)
		script.WriteString(`if [ -e ` + src + ` ]; then if [ -e ` + dst + ` ]; then if diff -rq ` + dst + ` ` + src + ` >/dev/null 2>&1; then printf 'SPITEM same %s\n' ` + dst + `; else printf 'SPITEM exists %s\n' ` + dst + `; fi; else printf 'SPITEM missing %s\n' ` + dst + `; fi; fi; `)
	}
	script.WriteString(`echo SPDIFF; for m in ` + joinQuoted(members) + `; do if [ -f "/$m" ] && [ -f ` + quote(dir) + `/"$m" ]; then diff -u "/$m" ` + quote(dir) + `/"$m" | sed "s#` + dir + `#(recycle bin)#"; fi; done | head -c 60000`)
	output, err := h.Service.run(ctx, user, point.HostID, script.String(), time.Minute)
	if err != nil && !strings.Contains(output, "SPDIFF") {
		return Preview{}, err
	}
	preview := Preview{SideTarget: "<path>.restored-" + stampSuffix(time.Now())}
	head, diff, _ := strings.Cut(output, "SPDIFF")
	for _, line := range strings.Split(head, "\n") {
		if value, ok := strings.CutPrefix(strings.TrimSpace(line), "SPITEM "); ok {
			state, name, _ := strings.Cut(value, " ")
			preview.Items = append(preview.Items, PreviewItem{Name: name, State: state})
		}
	}
	preview.Diff = strings.TrimSpace(diff)
	if point.Meta["after"] == "nginx" {
		preview.Notes = append(preview.Notes, "nginx")
	}
	return preview, nil
}

func joinQuoted(values []string) string {
	out := make([]string, len(values))
	for i, value := range values {
		out[i] = quote(value)
	}
	return strings.Join(out, " ")
}

func (h PathsHandler) Restore(ctx context.Context, user hosts.User, point *Point, payload []byte, options Options) (Restoration, error) {
	members, err := h.members(*point)
	if err != nil {
		return Restoration{}, err
	}
	if len(payload) == 0 {
		return Restoration{}, ErrGone
	}
	file, err := h.Service.upload(ctx, user, point.HostID, payload)
	if err != nil {
		return Restoration{}, err
	}
	dir := "/var/tmp/sp-restore-" + newID()
	defer func() {
		_, _ = h.Service.run(context.WithoutCancel(ctx), user, point.HostID, "rm -rf -- "+quote(dir)+" "+quote(file), 30*time.Second)
	}()
	suffix := stampSuffix(h.Service.now())
	script := "set -e; umask 022; mkdir -p -- " + quote(dir) + "; tar -xzpf " + quote(file) + " -C " + quote(dir) + "; " + manifestScript(dir, members) + "; set +e; " + placeScript(dir, members, options.Mode, suffix)
	output, err := h.Service.run(ctx, user, point.HostID, script, 2*time.Minute)
	targets, aside := placed(output)
	restoration := Restoration{Mode: options.Mode, Target: strings.Join(targets, ", "), Undo: map[string]string{"placed": strings.Join(targets, "\n"), "aside": strings.Join(aside, "\n")}}
	if err != nil {
		_ = h.Revert(context.WithoutCancel(ctx), user, point, restoration)
		return Restoration{}, err
	}
	if len(targets) == 0 {
		return Restoration{}, errors.New("nothing was restored")
	}
	got, _ := parseManifest(output)
	restoration.Verified, restoration.Detail = verify(point.Manifest, got)
	inPlace := len(aside) > 0 || !strings.Contains(restoration.Target, ".restored-")
	if after := afterScript(point.Meta["after"]); after != "" && inPlace {
		if out, err := h.Service.run(ctx, user, point.HostID, after, 2*time.Minute); err != nil {
			_ = h.Revert(context.WithoutCancel(ctx), user, point, restoration)
			return Restoration{}, fmt.Errorf("the restored config was rejected and put back: %s", lastLine(out))
		}
	}
	return restoration, nil
}

func (h PathsHandler) Revert(ctx context.Context, user hosts.User, point *Point, restoration Restoration) error {
	var script strings.Builder
	for _, target := range splitLines(restoration.Undo["placed"]) {
		script.WriteString("rm -rf -- " + quote(target) + "; ")
	}
	for _, pair := range splitLines(restoration.Undo["aside"]) {
		original, kept, ok := strings.Cut(pair, "\t")
		if !ok {
			original, kept, ok = strings.Cut(pair, " ")
		}
		if ok {
			script.WriteString("mv -- " + quote(kept) + " " + quote(original) + "; ")
		}
	}
	if script.Len() == 0 {
		return nil
	}
	if after := afterScript(point.Meta["after"]); after != "" {
		script.WriteString(after + " || true")
	}
	_, err := h.Service.run(ctx, user, point.HostID, script.String(), 2*time.Minute)
	return err
}

func (h PathsHandler) Discard(context.Context, Point) error { return nil }

func (h PathsHandler) Signals(point Point) []healthSignal { return serviceSignals(point) }

func splitLines(text string) []string {
	out := []string{}
	for _, line := range strings.Split(text, "\n") {
		if line = strings.TrimSpace(line); line != "" {
			out = append(out, line)
		}
	}
	return out
}

// Manifests reads the manifest of host paths (for the file recycle bin).
func (s *Service) Manifest(ctx context.Context, user hosts.User, hostID string, paths []string) (Manifest, error) {
	members, err := relPaths(paths)
	if err != nil {
		return Manifest{}, err
	}
	output, err := s.run(ctx, user, hostID, manifestScript("/", members), 10*time.Minute)
	if err != nil {
		return Manifest{}, err
	}
	manifest, ok := parseManifest(output)
	if !ok {
		return Manifest{}, errors.New("no manifest")
	}
	return manifest, nil
}

// SizeOf measures paths on a host in bytes (-1 when unknown).
func (s *Service) SizeOf(ctx context.Context, user hosts.User, hostID string, paths []string) int64 {
	quoted := make([]string, 0, len(paths))
	for _, item := range paths {
		quoted = append(quoted, quote(item))
	}
	output, err := s.run(ctx, user, hostID, "du -scb -- "+strings.Join(quoted, " ")+" 2>/dev/null | tail -n1 | cut -f1", 5*time.Minute)
	if err != nil {
		return -1
	}
	size, err := strconv.ParseInt(strings.TrimSpace(output), 10, 64)
	if err != nil {
		return -1
	}
	return size
}

// FreeBytes reads the free space of the disk holding HostDir.
func (s *Service) FreeBytes(ctx context.Context, hostID string) int64 {
	system := hosts.User{ID: "system", Role: "admin"}
	output, err := s.run(ctx, system, hostID, "d="+quote(HostDir)+"; while [ ! -d \"$d\" ]; do d=$(dirname -- \"$d\"); done; df -PB1 -- \"$d\" | awk 'NR==2{print $4}'", 30*time.Second)
	if err != nil {
		return -1
	}
	free, err := strconv.ParseInt(strings.TrimSpace(output), 10, 64)
	if err != nil {
		return -1
	}
	return free
}

// RemoveHostFile deletes a point's file on a host; it must be under dir.
func (s *Service) RemoveHostFile(ctx context.Context, hostID, file, dir string) error {
	clean := path.Clean(file)
	if file == "" || !strings.HasPrefix(clean, strings.TrimSuffix(dir, "/")+"/") {
		return nil
	}
	_, err := s.run(ctx, hosts.User{ID: "system", Role: "admin"}, hostID, "rm -f -- "+quote(clean), time.Minute)
	return err
}
