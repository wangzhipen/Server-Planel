package recovery

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/hosts"
)

// systemUser is what a Linux account delete removes besides its home
// folder: its passwd and shadow lines and its groups.
type systemUser struct {
	Passwd string `json:"passwd"`
	Shadow string `json:"shadow"`
	Groups string `json:"groups"`
	Home   string `json:"home"`
}

var userName = regexp.MustCompile(`^[a-z_][a-z0-9_-]{0,31}$`)

// SnapshotSystemUser keeps a Linux account before it is deleted: its
// account lines in the panel (sealed: the shadow line holds the password
// hash) and its home folder archived on the host.
func (s *Service) SnapshotSystemUser(ctx context.Context, user hosts.User, hostID, name string) (Taken, error) {
	if !userName.MatchString(name) {
		return Taken{}, fmt.Errorf("%w: account name", ErrInvalid)
	}
	archive := HostDir + "/user-" + newID() + ".tar.gz"
	script := `N=` + quote(name) + `; getent passwd "$N" >/dev/null || exit 3; ` +
		`echo "SPPASSWD $(getent passwd "$N")"; echo "SPSHADOW $(getent shadow "$N")"; echo "SPGROUPS $(id -Gn "$N" | tr ' ' ',')"; ` +
		`H=$(getent passwd "$N" | cut -d: -f6); ` +
		`if [ -n "$H" ] && [ "$H" != / ] && [ -d "$H" ]; then set -e; umask 077; mkdir -p -- ` + quote(HostDir) + `; ` +
		`tar -czpf ` + quote(archive) + ` -C / "${H#/}"; echo "SPHOME $H"; echo "SPSIZE $(stat -c %s -- ` + quote(archive) + `)"; ` + itemManifestExpr(`"$H"`) + `; fi`
	output, err := s.run(ctx, user, hostID, script, time.Hour)
	if err != nil {
		_, _ = s.run(context.WithoutCancel(ctx), user, hostID, "rm -f -- "+quote(archive), time.Minute)
		if strings.Contains(err.Error(), "(exit 3)") {
			return Taken{}, ErrNothing
		}
		return Taken{}, err
	}
	account := systemUser{}
	taken := Taken{Meta: map[string]string{"account": name, "label": name}}
	for _, line := range strings.Split(output, "\n") {
		line = strings.TrimSpace(line)
		switch {
		case strings.HasPrefix(line, "SPPASSWD "):
			account.Passwd = strings.TrimPrefix(line, "SPPASSWD ")
		case strings.HasPrefix(line, "SPSHADOW "):
			account.Shadow = strings.TrimPrefix(line, "SPSHADOW ")
		case strings.HasPrefix(line, "SPGROUPS "):
			account.Groups = strings.TrimPrefix(line, "SPGROUPS ")
		case strings.HasPrefix(line, "SPHOME "):
			account.Home = strings.TrimPrefix(line, "SPHOME ")
			taken.Location = archive
		case strings.HasPrefix(line, "SPSIZE "):
			taken.Size, _ = strconv.ParseInt(strings.TrimPrefix(line, "SPSIZE "), 10, 64)
		}
	}
	if account.Passwd == "" {
		return Taken{}, errors.New("the account could not be read")
	}
	taken.Manifest, _ = parseManifest(output)
	taken.Meta["home"] = account.Home
	taken.Payload, _ = json.Marshal(account)
	if taken.Size < int64(len(taken.Payload)) {
		taken.Size = int64(len(taken.Payload))
	}
	return taken, nil
}

// SystemUserHandler restores a Linux account and its home folder.
type SystemUserHandler struct{ Service *Service }

func decodeSystemUser(payload []byte) (systemUser, []string, error) {
	var account systemUser
	if err := json.Unmarshal(payload, &account); err != nil || account.Passwd == "" {
		return systemUser{}, nil, ErrGone
	}
	fields := strings.Split(account.Passwd, ":")
	if len(fields) < 7 || !userName.MatchString(fields[0]) {
		return systemUser{}, nil, fmt.Errorf("%w: the kept account line is damaged", ErrInvalid)
	}
	return account, fields, nil
}

func (h SystemUserHandler) Preview(ctx context.Context, user hosts.User, point Point, payload []byte) (Preview, error) {
	account, fields, err := decodeSystemUser(payload)
	if err != nil {
		return Preview{}, err
	}
	output, err := h.Service.run(ctx, user, point.HostID, `if getent passwd `+quote(fields[0])+` >/dev/null; then echo SPEXISTS; fi; if [ -n `+quote(account.Home)+` ] && [ -e `+quote(account.Home)+` ]; then echo SPHOMEEXISTS; fi; true`, time.Minute)
	if err != nil {
		return Preview{}, err
	}
	preview := Preview{Modes: []string{ModeAuto}}
	state := "missing"
	if strings.Contains(output, "SPEXISTS") {
		state = "exists"
		preview.Conflicts++
	}
	preview.Items = append(preview.Items, PreviewItem{Name: fields[0], State: state, Detail: fmt.Sprintf("uid %s, groups %s", fields[2], account.Groups)})
	if account.Home != "" {
		home := "missing"
		if strings.Contains(output, "SPHOMEEXISTS") {
			home = "exists"
			preview.SideTarget = account.Home + ".restored-" + stampSuffix(h.Service.now())
		}
		preview.Items = append(preview.Items, PreviewItem{Name: account.Home, State: home, Size: point.Manifest.Bytes, Detail: fmt.Sprintf("%d files", point.Manifest.Files)})
	}
	return preview, nil
}

func (h SystemUserHandler) Restore(ctx context.Context, user hosts.User, point *Point, payload []byte, _ Options) (Restoration, error) {
	account, fields, err := decodeSystemUser(payload)
	if err != nil {
		return Restoration{}, err
	}
	name, uid, gid, gecos, home, shell := fields[0], fields[2], fields[3], fields[4], fields[5], fields[6]
	// The password hash travels as a file, never in the command text.
	hash := ""
	if parts := strings.Split(account.Shadow, ":"); len(parts) > 1 {
		hash = parts[1]
	}
	secret, err := h.Service.upload(ctx, user, point.HostID, []byte(hash))
	if err != nil {
		return Restoration{}, err
	}
	script := `set -e; N=` + quote(name) + `; S=` + quote(secret) + `; trap 'rm -f -- "$S"' EXIT; ` +
		`if getent passwd "$N" >/dev/null; then echo "the account exists again; delete it first" >&2; exit 4; fi; ` +
		`getent group ` + quote(gid) + ` >/dev/null || groupadd -g ` + quote(gid) + ` "$N"; ` +
		`U=` + quote(uid) + `; if getent passwd "$U" >/dev/null; then U=; fi; ` +
		`useradd ${U:+-u "$U"} -g ` + quote(gid) + ` -d ` + quote(home) + ` -s ` + quote(shell) + ` -c ` + quote(gecos) + ` -M "$N"; echo SPCREATED; ` +
		`P=$(cat -- "$S"); if [ -n "$P" ]; then usermod -p "$P" "$N"; fi; `
	for _, group := range strings.Split(account.Groups, ",") {
		if group = strings.TrimSpace(group); group != "" && group != name && userName.MatchString(group) {
			script += `if getent group ` + quote(group) + ` >/dev/null; then usermod -aG ` + quote(group) + ` "$N"; fi; `
		}
	}
	restoration := Restoration{Mode: ModeAuto, Target: name, Undo: map[string]string{"account": name}}
	target := ""
	if point.Location != "" && home != "" && home != "/" {
		target = home
		if exists, _ := h.Service.run(ctx, user, point.HostID, `if [ -e `+quote(home)+` ]; then echo SPEXISTS; fi; true`, time.Minute); strings.Contains(exists, "SPEXISTS") {
			target = home + ".restored-" + stampSuffix(h.Service.now())
			restoration.Mode = ModeSide
		}
		work := "/var/tmp/sp-restore-" + newID()
		script += `[ -f ` + quote(point.Location) + ` ] || { echo "the home archive is no longer on the host" >&2; exit 5; }; ` +
			`mkdir -p -- ` + quote(work) + `; tar -xzpf ` + quote(point.Location) + ` -C ` + quote(work) + `; ` +
			`mv -- ` + quote(work+home) + ` ` + quote(target) + `; rm -rf -- ` + quote(work) + `; echo SPHOMEPLACED; ` + itemManifestScript(target)
		restoration.Undo["home"] = target
	}
	output, err := h.Service.run(ctx, user, point.HostID, script, time.Hour)
	if !strings.Contains(output, "SPHOMEPLACED") {
		delete(restoration.Undo, "home")
	}
	if err != nil {
		if strings.Contains(output, "SPCREATED") {
			_ = h.Revert(context.WithoutCancel(ctx), user, point, restoration)
		}
		return Restoration{}, err
	}
	if restoration.Undo["home"] != "" {
		restoration.Target += ", " + target
		got, _ := parseManifest(output)
		restoration.Verified, restoration.Detail = verify(point.Manifest, got)
	} else {
		restoration.Verified, restoration.Detail = true, "account restored"
	}
	return restoration, nil
}

func (h SystemUserHandler) Revert(ctx context.Context, user hosts.User, point *Point, restoration Restoration) error {
	name := restoration.Undo["account"]
	if !userName.MatchString(name) {
		return ErrGone
	}
	script := `userdel ` + quote(name) + ` 2>/dev/null || true; `
	if home := restoration.Undo["home"]; home != "" && home != "/" {
		script += `rm -rf -- ` + quote(home) + `; `
	}
	_, err := h.Service.run(ctx, user, point.HostID, script, 10*time.Minute)
	return err
}

func (h SystemUserHandler) Discard(ctx context.Context, point Point) error {
	if point.Location == "" {
		return nil
	}
	return h.Service.RemoveHostFile(ctx, point.HostID, point.Location, HostDir)
}
