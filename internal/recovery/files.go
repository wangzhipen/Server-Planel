package recovery

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"path"
	"strconv"
	"strings"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/hosts"
)

// itemManifestScript prints the manifest of one file or directory, with
// names relative to it, so the same content in another place matches.
func itemManifestScript(target string) string { return itemManifestExpr(quote(target)) }

// itemManifestExpr is itemManifestScript for a shell word (a quoted path
// or a variable).
func itemManifestExpr(word string) string {
	return `( p=` + word + `; if [ -d "$p" ] && [ ! -L "$p" ]; then cd "$p" || exit 0; ` +
		`N=$(find . -type f | wc -l); B=$(find . -type f -printf '%s\n' | awk '{s+=$1} END {print s+0}'); ` +
		`if [ "$B" -le 536870912 ]; then H=$(find . -type f -print0 | sort -z | xargs -0 -r sha256sum | sha256sum | cut -c1-64); else H=L$(find . -type f -printf '%p %s\n' | sort | sha256sum | cut -c1-63); fi; ` +
		`elif [ -f "$p" ]; then N=1; B=$(stat -c %s -- "$p"); if [ "$B" -le 536870912 ]; then H=$(sha256sum < "$p" | cut -c1-64); else H=L$(printf '%s' "$B" | sha256sum | cut -c1-63); fi; ` +
		`else N=0; B=0; H=-; fi; echo "SPMANIFEST $N $B $H" )`
}

// ItemManifest reads the manifest of one host path.
func (s *Service) ItemManifest(ctx context.Context, user hosts.User, hostID, target string) (Manifest, error) {
	output, err := s.run(ctx, user, hostID, itemManifestScript(target), 10*time.Minute)
	if err != nil {
		return Manifest{}, err
	}
	manifest, ok := parseManifest(output)
	if !ok {
		return Manifest{}, errors.New("no manifest")
	}
	return manifest, nil
}

// FileHandler restores what the file recycle bin holds (deleted files and
// directories, website and app data folders). The point's Location is
// the recycle bin path; Meta "original" is where it was.
type FileHandler struct{ Service *Service }

func (h FileHandler) Preview(ctx context.Context, user hosts.User, point Point, _ []byte) (Preview, error) {
	original := point.Meta["original"]
	output, err := h.Service.run(ctx, user, point.HostID, `t=`+quote(point.Location)+`; o=`+quote(original)+`; [ -e "$t" ] || [ -L "$t" ] || { echo SPGONE; exit 0; }; if [ -e "$o" ] || [ -L "$o" ]; then echo "SPEXISTS $(du -sb -- "$o" 2>/dev/null | cut -f1)"; else echo SPMISSING; fi`, time.Minute)
	if err != nil {
		return Preview{}, err
	}
	if strings.Contains(output, "SPGONE") {
		return Preview{}, fmt.Errorf("%w: the content is no longer in the host's recycle bin", ErrGone)
	}
	item := PreviewItem{Name: original, State: "missing", Size: point.Size, Detail: fmt.Sprintf("%d files", point.Manifest.Files)}
	for _, line := range strings.Split(output, "\n") {
		if value, ok := strings.CutPrefix(strings.TrimSpace(line), "SPEXISTS"); ok {
			item.State = "exists"
			size, _ := strconv.ParseInt(strings.TrimSpace(value), 10, 64)
			item.Detail = fmt.Sprintf("now %d bytes there; recycle bin %d bytes", size, point.Size)
		}
	}
	return Preview{Items: []PreviewItem{item}, SideTarget: original + ".restored-" + stampSuffix(h.Service.now())}, nil
}

func (h FileHandler) Restore(ctx context.Context, user hosts.User, point *Point, _ []byte, options Options) (Restoration, error) {
	original := point.Meta["original"]
	if point.Location == "" || original == "" {
		return Restoration{}, ErrGone
	}
	suffix := stampSuffix(h.Service.now())
	side, aside := original+".restored-"+suffix, original+".before-restore-"+suffix
	script := `t=` + quote(point.Location) + `; o=` + quote(original) + `; s=` + quote(side) + `; a=` + quote(aside) + `; ` +
		`[ -e "$t" ] || [ -L "$t" ] || { echo 'gone from the recycle bin' >&2; exit 2; }; target="$o"; ` +
		`if [ -e "$o" ] || [ -L "$o" ]; then `
	if options.Mode == ModeOverwrite {
		script += `mv -- "$o" "$a" || exit 3; echo SPASIDE; `
	} else {
		script += `target="$s"; `
	}
	script += `fi; mkdir -p -- "$(dirname -- "$target")" && mv -- "$t" "$target" || exit 4; echo "SPPLACED $target"; ` + itemManifestExpr(`"$target"`)
	output, err := h.Service.run(ctx, user, point.HostID, script, 10*time.Minute)
	if err != nil {
		return Restoration{}, err
	}
	targets, _ := placed(output)
	if len(targets) == 0 {
		return Restoration{}, errors.New("the restore did not confirm where it put the content")
	}
	restoration := Restoration{Mode: options.Mode, Target: targets[0], Undo: map[string]string{"placed": targets[0], "trash": point.Location}}
	if strings.Contains(output, "SPASIDE") {
		restoration.Undo["aside"] = aside
	}
	got, _ := parseManifest(output)
	restoration.Verified, restoration.Detail = verify(point.Manifest, got)
	point.Location = ""
	return restoration, nil
}

func (h FileHandler) Revert(ctx context.Context, user hosts.User, point *Point, restoration Restoration) error {
	placedPath, trash := restoration.Undo["placed"], restoration.Undo["trash"]
	if placedPath == "" || trash == "" {
		return ErrGone
	}
	script := `p=` + quote(placedPath) + `; t=` + quote(trash) + `; [ -e "$t" ] && { echo 'the recycle bin path is taken' >&2; exit 2; }; mkdir -p -- "$(dirname -- "$t")"; mv -- "$p" "$t" || exit 3; `
	if aside := restoration.Undo["aside"]; aside != "" {
		script += `mv -- ` + quote(aside) + ` ` + quote(point.Meta["original"]) + `; `
	}
	if _, err := h.Service.run(ctx, user, point.HostID, script, 10*time.Minute); err != nil {
		return err
	}
	point.Location = trash
	return nil
}

// Discard empties the recycle bin path.
func (h FileHandler) Discard(ctx context.Context, point Point) error {
	if point.Location == "" {
		return nil
	}
	if strings.ContainsAny(point.Location, "\x00\r\n") {
		return fmt.Errorf("%w: not a recycle bin path", ErrInvalid)
	}
	clean := path.Clean(point.Location)
	if !strings.HasPrefix(clean, "/") || strings.Contains(point.Location, "..") || path.Base(path.Dir(clean)) != ".server-panel-trash" || path.Base(clean) == "" || path.Base(clean) == "." || path.Base(clean) == ".server-panel-trash" {
		return fmt.Errorf("%w: not a recycle bin path", ErrInvalid)
	}
	system := hosts.User{ID: "system", Role: "admin"}
	_, err := h.Service.run(ctx, system, point.HostID, "rm -rf -- "+quote(clean), 10*time.Minute)
	return err
}

// VolumeHandler restores Docker volumes archived before removal. Location
// is the archive; Meta "volume", "driver", "labels" (JSON).
type VolumeHandler struct{ Service *Service }

// VolumeSize measures a volume's data (-1 when unknown).
func (s *Service) VolumeSize(ctx context.Context, user hosts.User, hostID, name string) int64 {
	output, err := s.run(ctx, user, hostID, `mp=$(docker volume inspect -f '{{.Mountpoint}}' `+quote(name)+`) && du -sb -- "$mp" | cut -f1`, 5*time.Minute)
	if err != nil {
		return -1
	}
	size, err := strconv.ParseInt(strings.TrimSpace(output), 10, 64)
	if err != nil {
		return -1
	}
	return size
}

// ArchiveVolume tars a volume's data into HostDir before it is removed.
func (s *Service) ArchiveVolume(ctx context.Context, user hosts.User, hostID, name string) (Taken, error) {
	archive := HostDir + "/volume-" + newID() + ".tar.gz"
	script := `set -e; mp=$(docker volume inspect -f '{{.Mountpoint}}' ` + quote(name) + `); umask 077; mkdir -p -- ` + quote(HostDir) + `; ` +
		`tar -czf ` + quote(archive) + ` -C "$mp" .; echo "SPSIZE $(stat -c %s -- ` + quote(archive) + `)"; ` +
		`echo "SPDRIVER $(docker volume inspect -f '{{.Driver}}' ` + quote(name) + `)"; echo "SPLABELS $(docker volume inspect -f '{{json .Labels}}' ` + quote(name) + `)"; ` +
		itemManifestExpr(`"$mp"`)
	output, err := s.run(ctx, user, hostID, script, 2*time.Hour)
	if err != nil {
		_, _ = s.run(context.WithoutCancel(ctx), user, hostID, "rm -f -- "+quote(archive), time.Minute)
		return Taken{}, err
	}
	taken := Taken{Location: archive, Meta: map[string]string{"volume": name}}
	for _, line := range strings.Split(output, "\n") {
		line = strings.TrimSpace(line)
		if value, ok := strings.CutPrefix(line, "SPSIZE "); ok {
			taken.Size, _ = strconv.ParseInt(value, 10, 64)
		}
		if value, ok := strings.CutPrefix(line, "SPDRIVER "); ok {
			taken.Meta["driver"] = value
		}
		if value, ok := strings.CutPrefix(line, "SPLABELS "); ok && value != "null" {
			taken.Meta["labels"] = value
		}
	}
	taken.Manifest, _ = parseManifest(output)
	return taken, nil
}

func (h VolumeHandler) Preview(ctx context.Context, user hosts.User, point Point, _ []byte) (Preview, error) {
	name := point.Meta["volume"]
	output, err := h.Service.run(ctx, user, point.HostID, `[ -f `+quote(point.Location)+` ] || { echo SPGONE; exit 0; }; if docker volume inspect `+quote(name)+` >/dev/null 2>&1; then echo SPEXISTS; else echo SPMISSING; fi`, time.Minute)
	if err != nil {
		return Preview{}, err
	}
	if strings.Contains(output, "SPGONE") {
		return Preview{}, fmt.Errorf("%w: the archive is no longer on the host", ErrGone)
	}
	state := "missing"
	if strings.Contains(output, "SPEXISTS") {
		state = "exists"
	}
	return Preview{Items: []PreviewItem{{Name: name, State: state, Size: point.Manifest.Bytes, Detail: fmt.Sprintf("%d files", point.Manifest.Files)}}, SideTarget: volumeSide(name, stampSuffix(h.Service.now()))}, nil
}

func volumeSide(name, suffix string) string { return name + "-restored-" + suffix }

func (h VolumeHandler) Restore(ctx context.Context, user hosts.User, point *Point, _ []byte, options Options) (Restoration, error) {
	name := point.Meta["volume"]
	suffix := stampSuffix(h.Service.now())
	side := volumeSide(name, suffix)
	labels := ""
	var parsed map[string]string
	if json.Unmarshal([]byte(point.Meta["labels"]), &parsed) == nil {
		for key, value := range parsed {
			labels += " --label " + quote(key+"="+value)
		}
	}
	driver := point.Meta["driver"]
	if driver == "" {
		driver = "local"
	}
	script := `set -e; a=` + quote(point.Location) + `; [ -f "$a" ] || { echo 'the archive is gone' >&2; exit 2; }; v=` + quote(name) + `; created=0; aside=; ` +
		`if docker volume inspect "$v" >/dev/null 2>&1; then `
	if options.Mode == ModeOverwrite {
		script += `mp=$(docker volume inspect -f '{{.Mountpoint}}' "$v"); aside="$(dirname -- "$mp")/_before-restore-` + suffix + `"; mkdir -p -- "$aside"; find "$mp" -mindepth 1 -maxdepth 1 -exec mv -t "$aside" -- {} +; echo "SPASIDE $aside"; `
	} else {
		script += `v=` + quote(side) + `; docker volume create --driver ` + quote(driver) + labels + ` "$v" >/dev/null; created=1; `
	}
	script += `else docker volume create --driver ` + quote(driver) + labels + ` "$v" >/dev/null; created=1; fi; ` +
		`mp=$(docker volume inspect -f '{{.Mountpoint}}' "$v"); tar -xzpf "$a" -C "$mp"; echo "SPPLACED $v"; echo "SPCREATED $created"; ` +
		itemManifestExpr(`"$mp"`)
	output, err := h.Service.run(ctx, user, point.HostID, script, 2*time.Hour)
	if err != nil {
		return Restoration{}, err
	}
	targets, _ := placed(output)
	if len(targets) == 0 {
		return Restoration{}, errors.New("the restore did not confirm the volume")
	}
	restoration := Restoration{Mode: options.Mode, Target: targets[0], Undo: map[string]string{"volume": targets[0], "created": boolText(strings.Contains(output, "SPCREATED 1"))}}
	for _, line := range strings.Split(output, "\n") {
		if value, ok := strings.CutPrefix(strings.TrimSpace(line), "SPASIDE "); ok {
			restoration.Undo["aside"] = value
		}
	}
	got, _ := parseManifest(output)
	restoration.Verified, restoration.Detail = verify(point.Manifest, got)
	return restoration, nil
}

func boolText(value bool) string {
	if value {
		return "1"
	}
	return "0"
}

func (h VolumeHandler) Revert(ctx context.Context, user hosts.User, point *Point, restoration Restoration) error {
	volume := restoration.Undo["volume"]
	if volume == "" {
		return ErrGone
	}
	script := ""
	if restoration.Undo["created"] == "1" {
		script = `docker volume rm ` + quote(volume)
	} else if aside := restoration.Undo["aside"]; aside != "" {
		script = `set -e; mp=$(docker volume inspect -f '{{.Mountpoint}}' ` + quote(volume) + `); find "$mp" -mindepth 1 -maxdepth 1 -exec rm -rf -- {} +; find ` + quote(aside) + ` -mindepth 1 -maxdepth 1 -exec mv -t "$mp" -- {} +; rmdir -- ` + quote(aside)
	}
	if script == "" {
		return nil
	}
	_, err := h.Service.run(ctx, user, point.HostID, script, 30*time.Minute)
	return err
}

func (h VolumeHandler) Discard(ctx context.Context, point Point) error {
	if point.Location == "" || path.Dir(point.Location) != HostDir {
		return nil
	}
	_, err := h.Service.run(ctx, hosts.User{ID: "system", Role: "admin"}, point.HostID, "rm -f -- "+quote(point.Location), time.Minute)
	return err
}

func (h VolumeHandler) Signals(Point) []healthSignal {
	return serviceSignals(Point{Meta: map[string]string{"service": "docker"}})
}
