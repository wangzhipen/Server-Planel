package security

import (
	"context"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"sort"
	"strings"
	"time"
)

// Host isolation cuts a host off the network except for the panel, for
// containing a compromise while it is investigated: the panel's addresses
// (and any the administrator keeps) stay reachable, everything else in and
// out stops, existing connections included. The host undoes it by itself
// within 2 minutes unless the panel confirms it can still reach the host
// afterwards, and a reboot lifts it.

//go:embed isohelper.sh
var isoHelper string

const isoHelperPath = workDir + "/iso.sh"

// MaxIsolationKeep bounds the extra addresses kept reachable.
const MaxIsolationKeep = 10

// ErrIsolation is a change the host refused or could not confirm; its message says why.
var ErrIsolation = errors.New("host isolation")

// isolationSettle is the pause before the panel checks it still reaches the host.
var isolationSettle = 2 * time.Second

type Isolation struct {
	HostID   string    `json:"hostId"`
	HostName string    `json:"hostName,omitempty"`
	Active   bool      `json:"active"`
	Allowed  []string  `json:"allowed"`
	By       string    `json:"by"`
	Note     string    `json:"note,omitempty"`
	At       time.Time `json:"at"`
}

// isolationKeep checks the extra addresses: IPv4 only, not loopback, at
// most MaxIsolationKeep.
func isolationKeep(values []string) ([]string, error) {
	out := []string{}
	seen := map[string]bool{}
	for _, value := range values {
		value = strings.TrimSpace(value)
		if value == "" {
			continue
		}
		ip := net.ParseIP(value)
		if ip == nil || ip.To4() == nil || ip.IsLoopback() || ip.IsUnspecified() {
			return nil, fmt.Errorf("%w: %q is not an IPv4 address", ErrInvalid, value)
		}
		if !seen[ip.String()] {
			seen[ip.String()] = true
			out = append(out, ip.String())
		}
	}
	if len(out) > MaxIsolationKeep {
		return nil, fmt.Errorf("%w: keep at most %d addresses", ErrInvalid, MaxIsolationKeep)
	}
	sort.Strings(out)
	return out, nil
}

// helperFailure is what a helper printed after __FAILED__, or all of it.
func helperFailure(output string) string {
	message := strings.TrimSpace(output)
	if index := strings.Index(message, "__FAILED__"); index >= 0 {
		message = strings.TrimSpace(message[index+len("__FAILED__"):])
	}
	return clip(message, 300)
}

func (s *Service) linuxHost(ctx context.Context, hostID string) (HostRef, error) {
	for _, host := range s.hostsList(ctx) {
		if host.ID != hostID {
			continue
		}
		if strings.Contains(strings.ToLower(host.OS), "windows") {
			return host, fmt.Errorf("%w: isolation is for Linux hosts", ErrInvalid)
		}
		return host, nil
	}
	return HostRef{}, ErrNotFound
}

// Isolate cuts the host off except for the panel and keep.
func (s *Service) Isolate(ctx context.Context, hostID string, keep []string, note, by string) (Isolation, error) {
	host, err := s.linuxHost(ctx, hostID)
	if err != nil {
		return Isolation{}, err
	}
	keep, err = isolationKeep(keep)
	if err != nil {
		return Isolation{}, err
	}
	// Over SSH the panel's address is the session's source, which sudo
	// would hide from the helper.
	if output, _, err := s.run(ctx, hostID, `echo "__SC__ ${SSH_CLIENT%% *}"`, 30*time.Second); err == nil {
		if _, after, ok := strings.Cut(output, "__SC__ "); ok {
			if ip := net.ParseIP(strings.TrimSpace(strings.SplitN(after, "\n", 2)[0])); ip != nil && ip.To4() != nil {
				keep = append(keep, ip.String())
			}
		}
	}
	extra := "-"
	if len(keep) > 0 {
		extra = strings.Join(keep, ",")
	}
	token := "iso-" + newID()
	output, err := s.runHelper(ctx, hostID, isoHelperPath, isoHelper, "on "+token+" "+extra, 60*time.Second)
	if err != nil {
		return Isolation{}, err
	}
	_, allowed, pending := strings.Cut(output, "__PENDING__ ")
	if !pending {
		return Isolation{}, fmt.Errorf("%w: the host was not isolated: %s", ErrIsolation, helperFailure(output))
	}
	allowedList := strings.Split(strings.TrimSpace(strings.SplitN(allowed, "\n", 2)[0]), ",")
	// A fresh round trip through the new rules proves the panel still gets in.
	time.Sleep(isolationSettle)
	output, err = s.runHelper(ctx, hostID, isoHelperPath, isoHelper, "confirm "+token, 60*time.Second)
	if err != nil || !strings.Contains(output, "__CONFIRMED__") {
		return Isolation{}, fmt.Errorf("%w: after isolating, the panel could not reach the host again; the host lifts the isolation by itself within 2 minutes", ErrIsolation)
	}
	state := Isolation{HostID: hostID, HostName: host.Name, Active: true, Allowed: allowedList, By: by, Note: clip(strings.TrimSpace(note), 300), At: s.now().UTC()}
	_ = s.Store.SaveReport(ctx, hostID, "isolation", state, s.now())
	return state, nil
}

// Unisolate lifts a host's isolation.
func (s *Service) Unisolate(ctx context.Context, hostID, by string) (Isolation, error) {
	host, err := s.linuxHost(ctx, hostID)
	if err != nil {
		return Isolation{}, err
	}
	output, err := s.runHelper(ctx, hostID, isoHelperPath, isoHelper, "off", 60*time.Second)
	if err != nil {
		return Isolation{}, err
	}
	if !strings.Contains(output, "__OFF__") {
		return Isolation{}, fmt.Errorf("%w: the isolation was not lifted: %s", ErrIsolation, helperFailure(output))
	}
	state := Isolation{HostID: hostID, HostName: host.Name, Allowed: []string{}, By: by, At: s.now().UTC()}
	_ = s.Store.SaveReport(ctx, hostID, "isolation", state, s.now())
	return state, nil
}

// IsolationStatus asks the host whether it is isolated now; a host that
// rebooted or undid it reports off even when the panel last isolated it.
func (s *Service) IsolationStatus(ctx context.Context, hostID string) (Isolation, error) {
	host, err := s.linuxHost(ctx, hostID)
	if err != nil {
		return Isolation{}, err
	}
	state := s.storedIsolation(ctx, hostID)
	state.HostID, state.HostName = hostID, host.Name
	output, err := s.runHelper(ctx, hostID, isoHelperPath, isoHelper, "status", 30*time.Second)
	if err != nil {
		return state, err
	}
	line := strings.TrimSpace(strings.SplitN(strings.TrimSpace(output), "\n", 2)[0])
	active := strings.HasPrefix(line, "ON")
	if active != state.Active {
		state.Active = active
		if fields := strings.Fields(line); active && len(fields) > 1 {
			state.Allowed = strings.Split(fields[1], ",")
		}
		if !active {
			state.Note = "主机上已不再隔离（重启或已解除）"
		}
		_ = s.Store.SaveReport(ctx, hostID, "isolation", state, s.now())
	}
	if state.Allowed == nil {
		state.Allowed = []string{}
	}
	return state, nil
}

func (s *Service) storedIsolation(ctx context.Context, hostID string) Isolation {
	var state Isolation
	if raw, _, err := s.Store.Report(ctx, hostID, "isolation"); err == nil && len(raw) > 0 {
		_ = json.Unmarshal(raw, &state)
	}
	return state
}

// Isolations lists the hosts the panel last left isolated.
func (s *Service) Isolations(ctx context.Context) []Isolation {
	out := []Isolation{}
	for _, host := range s.hostsList(ctx) {
		if state := s.storedIsolation(ctx, host.ID); state.Active {
			state.HostName = host.Name
			out = append(out, state)
		}
	}
	return out
}
