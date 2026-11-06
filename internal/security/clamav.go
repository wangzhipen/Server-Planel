package security

import (
	"context"
	"fmt"
	"github.com/dapenginfo/server-panel-v4/internal/hostlimit"
	"log"
	"strconv"
	"strings"
	"time"
)

// quickScanPaths are the places where dropped files usually land; a full
// scan covers the whole filesystem instead.
var quickScanPaths = []string{"/tmp", "/var/tmp", "/dev/shm", "/root", "/home", "/var/www", "/www/wwwroot", "/srv", "/opt", "/usr/local/bin", "/usr/local/sbin", "/etc/cron.d", "/var/spool/cron"}

func clamavJobBody(full bool) string {
	targets := `set --; for p in ` + strings.Join(quickScanPaths, " ") + `; do [ -e "$p" ] && set -- "$@" "$p"; done`
	if full {
		targets = `set -- /`
	}
	return hostlimit.Prefix + `command -v clamscan >/dev/null 2>&1 || { echo "__MISSING__ clamav"; exit 3; }
if command -v freshclam >/dev/null 2>&1; then
  SP_FRESH_TIMEOUT=""; command -v timeout >/dev/null 2>&1 && SP_FRESH_TIMEOUT="timeout 180"
  $SPL $SP_FRESH_TIMEOUT freshclam --quiet >"$D/$J.fresh" 2>&1 || echo "__FRESHCLAM_FAILED__ $(tail -n 2 "$D/$J.fresh" | tr '\n' ' ')"
fi
` + targets + `
$SPL clamscan -r -i --no-summary --max-filesize=50M --max-scansize=200M \
  --exclude-dir='^/proc' --exclude-dir='^/sys' --exclude-dir='^/dev/(pts|mqueue|hugepages)' --exclude-dir='^/run' \
  --exclude-dir='^/var/lib/(docker|containerd|kubelet|rancher)' --exclude-dir='^/var/lib/server-panel/tamper' \
  --exclude-dir='^` + quarantineDir + `' "$@" >"$D/$J.scan" 2>"$D/$J.err"
code=$?
echo "__SCAN__ $code"
[ "$code" -ge 2 ] && echo "__ERROR__ $(tail -n 3 "$D/$J.err" | tr '\n' ' ')"
grep ' FOUND$' "$D/$J.scan" | head -n 500 | while IFS= read -r line; do
  f=${line%: * FOUND}; sig=${line##*: }; sig=${sig% FOUND}
  [ -f "$f" ] || continue
  printf 'F\t%s\t%s\t%s\t%s\t%s\n' "$sig" "$(sha256sum "$f" 2>/dev/null | cut -d' ' -f1)" "$(stat -c %s "$f" 2>/dev/null)" "$(stat -c %Y "$f" 2>/dev/null)" "$f"
done
rm -f "$D/$J.scan" "$D/$J.err" "$D/$J.fresh"
`
}

// Detection is one file ClamAV flagged.
type Detection struct {
	Signature string    `json:"signature"`
	SHA256    string    `json:"sha256"`
	Size      int64     `json:"size"`
	Modified  time.Time `json:"modified"`
	Path      string    `json:"path"`
}

// ClamAVResult is what the panel keeps from one scan.
type ClamAVResult struct {
	Scope          string      `json:"scope"`
	Detections     []Detection `json:"detections"`
	Error          string      `json:"error,omitempty"`
	FreshclamError string      `json:"freshclamError,omitempty"`
	Verified       bool        `json:"verified"`
}

func parseClamAV(output, scope string) (ClamAVResult, bool) {
	result := ClamAVResult{Scope: scope, Detections: []Detection{}}
	if !strings.Contains(output, "__SCAN__") {
		return result, false
	}
	for _, line := range strings.Split(strings.ReplaceAll(output, "\r\n", "\n"), "\n") {
		switch {
		case strings.HasPrefix(line, "__SCAN__"):
			var code int
			if n, _ := fmt.Sscanf(line, "__SCAN__ %d", &code); n != 1 || code < 0 || code > 1 {
				result.Error = "scanner did not complete successfully"
			} else {
				result.Verified = true
			}
		case strings.HasPrefix(line, "__ERROR__"):
			if detail := strings.TrimSpace(strings.TrimPrefix(line, "__ERROR__")); detail != "" {
				result.Error = clip(detail, 400)
			}
		case strings.HasPrefix(line, "__FRESHCLAM_FAILED__"):
			result.FreshclamError = clip(strings.TrimPrefix(line, "__FRESHCLAM_FAILED__"), 400)
		case strings.HasPrefix(line, "F\t"):
			fields := strings.SplitN(line, "\t", 6)
			if len(fields) != 6 || !strings.HasPrefix(fields[5], "/") {
				continue
			}
			size, _ := strconv.ParseInt(fields[3], 10, 64)
			seconds, _ := strconv.ParseInt(fields[4], 10, 64)
			result.Detections = append(result.Detections, Detection{Signature: clip(fields[1], 200), SHA256: clip(fields[2], 64), Size: size, Modified: time.Unix(seconds, 0).UTC(), Path: clip(fields[5], 1024)})
		}
	}
	result.Verified = result.Verified && result.Error == ""
	return result, true
}

// resolveGoneDetections closes open detections whose file no longer exists. A
// scan cannot do this by itself: a quick scan says nothing about other paths.
func (s *Service) resolveGoneDetections(ctx context.Context, hostID string) {
	prefix := "clamav|" + hostID + "|"
	fingerprints, err := s.Store.OpenFingerprints(ctx, prefix)
	if err != nil {
		return
	}
	still := map[string]bool{}
	for start := 0; start < len(fingerprints); {
		var script strings.Builder
		end := start
		for end < len(fingerprints) && script.Len() < 5000 {
			fmt.Fprintf(&script, "[ -e %s ] && echo %d\n", shellQuote(strings.TrimPrefix(fingerprints[end], prefix)), end)
			end++
		}
		output, _, err := s.run(ctx, hostID, asRoot(script.String()+"true"), 60*time.Second)
		if err != nil {
			return // unknown is not the same as gone
		}
		for _, line := range strings.Split(output, "\n") {
			if index, err := strconv.Atoi(strings.TrimSpace(line)); err == nil && index >= start && index < end {
				still[fingerprints[index]] = true
			}
		}
		start = end
	}
	if _, err := s.Store.ResolveMissing(ctx, prefix, still, s.now()); err != nil {
		log.Printf("security: clamav events %s: %v", hostID, err)
	}
}

func clamavEvents(hostID string, result ClamAVResult) []Event {
	events := make([]Event, 0, len(result.Detections))
	for _, item := range result.Detections {
		events = append(events, Event{
			Category: CategoryMalware, Rule: "clamav.detection", Severity: Critical, HostID: hostID,
			Fingerprint: "clamav|" + hostID + "|" + item.Path,
			Title:       "发现恶意文件：" + item.Signature,
			Detail:      "ClamAV 在 " + item.Path + " 检测到 " + item.Signature + "。建议先隔离该文件，再排查它是怎么出现的（上传目录、计划任务、弱口令账号等）。",
			Evidence: map[string]string{"tool": "ClamAV", "method": "signature", "path": item.Path, "signature": item.Signature, "sha256": item.SHA256,
				"size": strconv.FormatInt(item.Size, 10), "modified": item.Modified.Format(time.RFC3339)},
		})
	}
	return events
}

// Quarantine moves a flagged file into a root-only directory, remembering
// where it came from and its mode so it can be restored.
func quarantineScript(eventID, path string) (string, error) {
	if !jobIDPattern.MatchString(eventID) || !validHostPath(path) {
		return "", ErrInvalid
	}
	return asRoot(`Q=` + quarantineDir + `; id=` + eventID + `; f=` + shellQuote(path) + `
mkdir -p "$Q" && chmod 700 "$Q" || exit 1
[ -f "$f" ] || { echo __GONE__; exit 4; }
stat -c %a "$f" > "$Q/$id.mode"
printf '%s\n' "$f" > "$Q/$id.path"
mv -f -- "$f" "$Q/$id.bin" && chmod 000 "$Q/$id.bin" && echo __OK__`), nil
}

func restoreScript(eventID string) (string, error) {
	if !jobIDPattern.MatchString(eventID) {
		return "", ErrInvalid
	}
	return asRoot(`Q=` + quarantineDir + `; id=` + eventID + `
[ -f "$Q/$id.bin" ] || { echo __GONE__; exit 4; }
f=$(cat "$Q/$id.path"); [ -n "$f" ] || exit 1
[ -e "$f" ] && { echo __EXISTS__; exit 5; }
mkdir -p "$(dirname "$f")" && mv -f -- "$Q/$id.bin" "$f" && chmod "$(cat "$Q/$id.mode" 2>/dev/null || echo 600)" "$f" && rm -f "$Q/$id.path" "$Q/$id.mode" && echo __OK__`), nil
}

func purgeQuarantineScript(eventID string) (string, error) {
	if !jobIDPattern.MatchString(eventID) {
		return "", ErrInvalid
	}
	return asRoot(`Q=` + quarantineDir + `; id=` + eventID + `
[ -f "$Q/$id.bin" ] || { echo __GONE__; exit 4; }
rm -f -- "$Q/$id.bin" "$Q/$id.path" "$Q/$id.mode" && echo __OK__`), nil
}

func validHostPath(path string) bool {
	return strings.HasPrefix(path, "/") && len(path) <= 1024 && !strings.ContainsAny(path, "\x00\n\r") && !strings.Contains("/"+path+"/", "/../") && path != "/"
}
