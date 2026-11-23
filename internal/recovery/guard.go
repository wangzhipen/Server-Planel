package recovery

import (
	"context"
	"errors"
	"fmt"
	"path"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/hosts"
)

// KindGuard is a guarded directory's snapshot on its host (LA8): the
// directory guard keeps hourly snapshots, and one taken before a bulk
// delete becomes a recovery point. Meta "dir" is the directory, "store"
// its snapshot folder and "stamp" the snapshot.
const KindGuard Kind = "guard"

// ModeMissing puts back only the files that are gone, leaving everything
// that is there now alone.
const ModeMissing = "missing"

// GuardStoreRoot is where hosts keep directory snapshots.
const GuardStoreRoot = "/var/lib/server-panel/guard/"

var guardStamp = regexp.MustCompile(`^[0-9]{8}T[0-9]{4}Z$`)

// GuardHandler restores guarded directory snapshots.
type GuardHandler struct{ Service *Service }

// snapshotPath checks a point's meta and returns the snapshot folder.
func guardSnapshot(point Point) (dir, snapshot string, err error) {
	dir, store, stamp := point.Meta["dir"], point.Meta["store"], point.Meta["stamp"]
	if dir == "" || strings.ContainsAny(dir, "\x00\r\n") || strings.Contains(dir, "..") || !strings.HasPrefix(dir, "/") || !strings.HasPrefix(store, GuardStoreRoot) || strings.Contains(store, "..") || !guardStamp.MatchString(stamp) {
		return "", "", fmt.Errorf("%w: not a guard snapshot", ErrInvalid)
	}
	dir = path.Clean(dir)
	if dir == "/" || dir == "." {
		return "", "", fmt.Errorf("%w: not a guard snapshot", ErrInvalid)
	}
	return dir, store + "/" + stamp, nil
}

// missingExpr lists the snapshot's files that are gone from the directory
// ($p snapshot, $d directory), one relative path per line.
const missingExpr = `( cd "$p" && find . \( -type f -o -type l \) -print 2>/dev/null | while IFS= read -r f; do [ -e "$d/$f" ] || [ -L "$d/$f" ] || printf '%s\n' "$f"; done )`

func (h GuardHandler) Preview(ctx context.Context, user hosts.User, point Point, _ []byte) (Preview, error) {
	dir, snapshot, err := guardSnapshot(point)
	if err != nil {
		return Preview{}, err
	}
	script := `p=` + quote(snapshot) + `; d=` + quote(dir) + `; [ -d "$p" ] || { echo SPGONE; exit 0; }; ` +
		`if [ -d "$d" ]; then echo "SPEXISTS $(du -sb -- "$d" 2>/dev/null | cut -f1)"; ` + missingExpr + ` | awk '{n++; if (n <= 20) print "SPMISS", $0} END {print "SPMISSTOTAL", n+0}'; else echo SPMISSING; fi`
	output, err := h.Service.run(ctx, user, point.HostID, script, 10*time.Minute)
	if err != nil {
		return Preview{}, err
	}
	if strings.Contains(output, "SPGONE") {
		return Preview{}, fmt.Errorf("%w: the snapshot is no longer on the host", ErrGone)
	}
	item := PreviewItem{Name: dir, State: "missing", Size: point.Manifest.Bytes, Detail: fmt.Sprintf("%d files in the snapshot", point.Manifest.Files)}
	preview := Preview{DefaultMode: ModeSide, Modes: []string{ModeSide, ModeMissing, ModeOverwrite}, SideTarget: dir + ".restored-" + stampSuffix(h.Service.now())}
	missing := []string{}
	for _, line := range strings.Split(output, "\n") {
		line = strings.TrimSpace(line)
		if value, ok := strings.CutPrefix(line, "SPEXISTS"); ok {
			item.State = "exists"
			size, _ := strconv.ParseInt(strings.TrimSpace(value), 10, 64)
			item.Detail = fmt.Sprintf("now %d bytes there; snapshot %d files, %d bytes", size, point.Manifest.Files, point.Manifest.Bytes)
		}
		if value, ok := strings.CutPrefix(line, "SPMISS "); ok {
			missing = append(missing, value)
		}
		if value, ok := strings.CutPrefix(line, "SPMISSTOTAL "); ok {
			if n, _ := strconv.Atoi(value); n > 0 {
				preview.Notes = append(preview.Notes, "guard_missing")
			}
		}
	}
	if item.State == "missing" {
		preview.DefaultMode = ModeAuto
		preview.Modes = []string{ModeAuto}
	}
	preview.Items = []PreviewItem{item}
	for _, name := range missing {
		preview.Items = append(preview.Items, PreviewItem{Name: dir + "/" + strings.TrimPrefix(name, "./"), State: "missing"})
	}
	return preview, nil
}

func (h GuardHandler) Restore(ctx context.Context, user hosts.User, point *Point, _ []byte, options Options) (Restoration, error) {
	dir, snapshot, err := guardSnapshot(*point)
	if err != nil {
		return Restoration{}, err
	}
	suffix := stampSuffix(h.Service.now())
	side, aside := dir+".restored-"+suffix, dir+".before-restore-"+suffix
	list := HostDir + "/guard-" + newID() + ".list"
	head := `p=` + quote(snapshot) + `; d=` + quote(dir) + `; [ -d "$p" ] || { echo 'the snapshot is no longer on the host' >&2; exit 2; }; `
	var script string
	mode := options.Mode
	switch mode {
	case ModeMissing:
		script = head + `[ -d "$d" ] || { echo 'the directory is gone; restore it whole instead' >&2; exit 2; }; umask 077; mkdir -p -- ` + quote(HostDir) + `; l=` + quote(list) + `; ` +
			missingExpr + ` > "$l"; umask 022; cp -a -n -- "$p/." "$d/" || exit 4; echo "SPPLACED $d"; echo "SPCOUNT $(wc -l < "$l")"`
	case ModeOverwrite:
		script = head + `a=` + quote(aside) + `; if [ -e "$d" ]; then mv -- "$d" "$a" || exit 3; echo SPASIDE; fi; cp -a -- "$p" "$d" || exit 4; echo "SPPLACED $d"; ` + itemManifestExpr(`"$d"`)
	default:
		script = head + `t="$d"; if [ -e "$d" ] || [ -L "$d" ]; then t=` + quote(side) + `; fi; mkdir -p -- "$(dirname -- "$t")" && cp -a -- "$p" "$t" || exit 4; echo "SPPLACED $t"; ` + itemManifestExpr(`"$t"`)
		if mode == "" {
			mode = ModeSide
		}
	}
	output, err := h.Service.run(ctx, user, point.HostID, script, 2*time.Hour)
	if err != nil {
		return Restoration{}, err
	}
	targets, _ := placed(output)
	if len(targets) == 0 {
		return Restoration{}, errors.New("the restore did not confirm where it put the content")
	}
	restoration := Restoration{Mode: mode, Target: targets[0], Undo: map[string]string{"placed": targets[0]}}
	switch mode {
	case ModeMissing:
		restoration.Undo["list"] = list
		count := ""
		for _, line := range strings.Split(output, "\n") {
			if value, ok := strings.CutPrefix(strings.TrimSpace(line), "SPCOUNT "); ok {
				count = strings.TrimSpace(value)
			}
		}
		restoration.Verified, restoration.Detail = true, count+" missing files put back"
	default:
		if strings.Contains(output, "SPASIDE") {
			restoration.Undo["aside"] = aside
		}
		got, _ := parseManifest(output)
		restoration.Verified, restoration.Detail = verify(point.Manifest, got)
	}
	return restoration, nil
}

func (h GuardHandler) Revert(ctx context.Context, user hosts.User, point *Point, restoration Restoration) error {
	placedPath := restoration.Undo["placed"]
	if placedPath == "" {
		return ErrGone
	}
	var script string
	switch restoration.Mode {
	case ModeMissing:
		list := restoration.Undo["list"]
		if !strings.HasPrefix(list, HostDir+"/guard-") {
			return ErrGone
		}
		script = `d=` + quote(placedPath) + `; l=` + quote(list) + `; [ -f "$l" ] || exit 2; while IFS= read -r f; do rm -f -- "$d/$f"; done < "$l"; rm -f -- "$l"`
	default:
		if path.Clean(placedPath) == "/" || strings.Contains(placedPath, "..") {
			return fmt.Errorf("%w: unsafe restore target", ErrInvalid)
		}
		script = `rm -rf -- ` + quote(placedPath) + `; `
		if aside := restoration.Undo["aside"]; aside != "" {
			script += `mv -- ` + quote(aside) + ` ` + quote(placedPath) + `; `
		}
	}
	_, err := h.Service.run(ctx, user, point.HostID, script, 30*time.Minute)
	return err
}

// Discard keeps the snapshot: the directory guard prunes it once no point
// needs it.
func (h GuardHandler) Discard(context.Context, Point) error { return nil }
