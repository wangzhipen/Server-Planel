// Package vmlabdesktop keeps what the panel knows about the virtual machine
// labs in its users' desktop clients: each client reports its machines
// every few seconds while it runs, and picks up the power actions people
// asked for on the panel's pages with its next report. Nothing is stored:
// a client that reports again after the panel restarts is known again at
// once, and an action no client collected expires.
package vmlabdesktop

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"
)

const (
	// OnlineFor is how long after its last report a computer counts as
	// online; clients report every 10 seconds.
	OnlineFor = 45 * time.Second
	// forgetAfter drops computers that stopped reporting long ago.
	forgetAfter = 7 * 24 * time.Hour
	// actionsExpire: an action the client did not collect in this time
	// fails, rather than surprising someone hours later.
	actionsExpire = 2 * time.Minute
	maxMachines   = 200
	maxActions    = 50
)

var (
	ErrInvalid  = errors.New("invalid desktop lab request")
	ErrNotFound = errors.New("no such computer or machine")
	ErrDenied   = errors.New("the computer belongs to another user")
	ErrOffline  = errors.New("the computer's client is not running")
)

var (
	idPattern      = regexp.MustCompile(`^[0-9a-f]{12,64}$`)
	machinePattern = regexp.MustCompile(`^[0-9a-f]{12}$`)
	actions        = map[string]bool{"start": true, "shutdown": true, "reboot": true, "poweroff": true, "snapshot": true}
)

type Machine struct {
	ID         string  `json:"id"`
	Name       string  `json:"name"`
	Status     string  `json:"status"` // running, stopped, paused
	Image      string  `json:"image"`
	CPUs       int     `json:"cpus"`
	MemoryMB   int     `json:"memoryMb"`
	DiskGB     int     `json:"diskGb"`
	LabIP      string  `json:"labIp"`
	Agent      bool    `json:"agent"`
	Busy       bool    `json:"busy"`
	CPU        float64 `json:"cpu"`
	MemUsedMB  int64   `json:"memUsedMb"`
	MemTotalMB int64   `json:"memTotalMb"`
	Group      string  `json:"group"`
	// Drill: the restore drill that made the machine.
	Drill string `json:"drill,omitempty"`
}

type Action struct {
	ID        string    `json:"id"`
	MachineID string    `json:"machineId"`
	Action    string    `json:"action"`
	State     string    `json:"state"` // queued, sent, done, failed
	Error     string    `json:"error"`
	At        time.Time `json:"at"`
	By        string    `json:"-"`
	// Params go with drill actions (drill.create, drill.delete).
	Params map[string]string `json:"params,omitempty"`
	// Made is the machine a drill.create made.
	Made string `json:"made,omitempty"`
}

type Result struct {
	ID        string `json:"id"`
	OK        bool   `json:"ok"`
	Error     string `json:"error"`
	MachineID string `json:"machineId,omitempty"`
}

type Computer struct {
	ID       string    `json:"id"`
	Name     string    `json:"name"`
	Client   string    `json:"client"`
	Owner    string    `json:"-"`
	SeenAt   time.Time `json:"seenAt"`
	Online   bool      `json:"online"`
	Machines []Machine `json:"machines"`
	Actions  []Action  `json:"actions"`
	// What the client said about restore drills.
	LabReady     bool `json:"labReady"`
	OnBattery    bool `json:"onBattery"`
	DrillAllowed bool `json:"drillAllowed"`
}

type Registry struct {
	mu        sync.Mutex
	computers map[string]*Computer
	now       func() time.Time
}

func NewRegistry() *Registry {
	return &Registry{computers: map[string]*Computer{}, now: time.Now}
}

func clean(value string, limit int) string {
	value = strings.TrimSpace(strings.Map(func(r rune) rune {
		if r < 32 || r == 127 {
			return -1
		}
		return r
	}, value))
	if len(value) > limit {
		value = value[:limit]
	}
	return value
}

// Report records a client's machines and the results of actions it ran,
// and hands it the actions waiting for it.
func (r *Registry) Report(owner, computerID, name, client string, machines []Machine, results []Result) ([]Action, error) {
	if owner == "" || !idPattern.MatchString(computerID) || len(machines) > maxMachines {
		return nil, ErrInvalid
	}
	kept := make([]Machine, 0, len(machines))
	for _, machine := range machines {
		if !machinePattern.MatchString(machine.ID) {
			return nil, ErrInvalid
		}
		machine.Name, machine.Status, machine.Image, machine.LabIP = clean(machine.Name, 64), clean(machine.Status, 16), clean(machine.Image, 80), clean(machine.LabIP, 40)
		machine.Drill = clean(machine.Drill, 40)
		kept = append(kept, machine)
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	now := r.now()
	r.prune(now)
	computer := r.computers[computerID]
	if computer != nil && computer.Owner != owner {
		return nil, ErrDenied
	}
	if computer == nil {
		// Enforce per-owner (20) and global (200) caps to prevent unbounded memory growth.
		const maxPerOwner = 20
		const maxGlobal = 200
		ownerCount := 0
		var oldestOwnerID, oldestGlobalID string
		var oldestOwnerAt, oldestGlobalAt time.Time
		for id, c := range r.computers {
			if oldestGlobalID == "" || c.SeenAt.Before(oldestGlobalAt) {
				oldestGlobalID, oldestGlobalAt = id, c.SeenAt
			}
			if c.Owner == owner {
				ownerCount++
				if oldestOwnerID == "" || c.SeenAt.Before(oldestOwnerAt) {
					oldestOwnerID, oldestOwnerAt = id, c.SeenAt
				}
			}
		}
		if ownerCount >= maxPerOwner && oldestOwnerID != "" {
			delete(r.computers, oldestOwnerID)
		} else if len(r.computers) >= maxGlobal && oldestGlobalID != "" {
			delete(r.computers, oldestGlobalID)
		}
		computer = &Computer{ID: computerID, Owner: owner}
		r.computers[computerID] = computer
	}
	computer.Name, computer.Client, computer.SeenAt, computer.Machines = clean(name, 64), clean(client, 40), now, kept
	for _, result := range results {
		for index := range computer.Actions {
			action := &computer.Actions[index]
			if action.ID == result.ID && action.State == "sent" {
				action.State, action.Error = "done", ""
				action.Made = clean(result.MachineID, 12)
				if !result.OK {
					action.State, action.Error = "failed", clean(result.Error, 300)
				}
			}
		}
	}
	var out []Action
	for index := range computer.Actions {
		if action := &computer.Actions[index]; action.State == "queued" {
			action.State = "sent"
			out = append(out, *action)
		}
	}
	return out, nil
}

// prune expires actions and forgets computers gone for a week.
func (r *Registry) prune(now time.Time) {
	for id, computer := range r.computers {
		if now.Sub(computer.SeenAt) > forgetAfter {
			delete(r.computers, id)
			continue
		}
		kept := computer.Actions[:0]
		for _, action := range computer.Actions {
			if (action.State == "queued" || action.State == "sent") && now.Sub(action.At) > actionsExpire {
				action.State, action.Error = "failed", "the client did not answer in time"
			}
			if now.Sub(action.At) < time.Hour {
				kept = append(kept, action)
			}
		}
		computer.Actions = kept
	}
}

// List is the computers a user may see: their own, or every one for an admin.
func (r *Registry) List(user string, admin bool) []Computer {
	r.mu.Lock()
	defer r.mu.Unlock()
	now := r.now()
	r.prune(now)
	out := []Computer{}
	for _, computer := range r.computers {
		if computer.Owner != user && !admin {
			continue
		}
		copied := *computer
		copied.Online = now.Sub(computer.SeenAt) < OnlineFor
		copied.Machines = append([]Machine{}, computer.Machines...)
		copied.Actions = append([]Action{}, computer.Actions...)
		out = append(out, copied)
	}
	sort.Slice(out, func(a, b int) bool {
		return out[a].Name < out[b].Name || (out[a].Name == out[b].Name && out[a].ID < out[b].ID)
	})
	return out
}

// Queue asks a computer's client to act on one of its machines.
func (r *Registry) Queue(user string, admin bool, computerID, machineID, name string) (Action, error) {
	if !actions[name] {
		return Action{}, ErrInvalid
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	now := r.now()
	r.prune(now)
	computer := r.computers[computerID]
	if computer == nil {
		return Action{}, ErrNotFound
	}
	if computer.Owner != user && !admin {
		return Action{}, ErrDenied
	}
	if now.Sub(computer.SeenAt) >= OnlineFor {
		return Action{}, ErrOffline
	}
	found := false
	for _, machine := range computer.Machines {
		found = found || machine.ID == machineID
	}
	if !found {
		return Action{}, ErrNotFound
	}
	pending := 0
	for _, a := range computer.Actions {
		if a.State == "queued" || a.State == "sent" {
			pending++
		}
	}
	if pending >= maxActions {
		return Action{}, ErrInvalid
	}
	id := make([]byte, 8)
	_, _ = rand.Read(id)
	action := Action{ID: hex.EncodeToString(id), MachineID: machineID, Action: name, State: "queued", At: now, By: user}
	computer.Actions = append(computer.Actions, action)
	return action, nil
}

// Status is what a client reports about its lab besides its machines.
type Status struct {
	LabReady     bool
	OnBattery    bool
	DrillAllowed bool
}

// SetStatus records a client's lab status after its report.
func (r *Registry) SetStatus(owner, computerID string, status Status) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if computer := r.computers[computerID]; computer != nil && computer.Owner == owner {
		computer.LabReady, computer.OnBattery, computer.DrillAllowed = status.LabReady, status.OnBattery, status.DrillAllowed
	}
}

var drillActions = map[string]bool{"drill.create": true, "drill.delete": true}

// QueueDrill asks a computer's client to make (drill.create) or remove
// (drill.delete, only a machine a drill made) a restore drill's machine.
// Only administrators run drills.
func (r *Registry) QueueDrill(user string, admin bool, computerID, machineID, name string, params map[string]string) (Action, error) {
	if !admin {
		return Action{}, ErrDenied
	}
	if !drillActions[name] || params["drill"] == "" || len(params) > 8 {
		return Action{}, ErrInvalid
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	now := r.now()
	r.prune(now)
	computer := r.computers[computerID]
	if computer == nil {
		return Action{}, ErrNotFound
	}
	if now.Sub(computer.SeenAt) >= OnlineFor {
		return Action{}, ErrOffline
	}
	if name == "drill.create" {
		machineID = ""
	} else {
		found := false
		for _, machine := range computer.Machines {
			found = found || (machine.ID == machineID && machine.Drill != "" && machine.Drill == params["drill"])
		}
		if !found {
			return Action{}, ErrNotFound
		}
	}
	pending := 0
	for _, a := range computer.Actions {
		if a.State == "queued" || a.State == "sent" {
			pending++
		}
	}
	if pending >= maxActions {
		return Action{}, ErrInvalid
	}
	copied := map[string]string{}
	for key, value := range params {
		copied[clean(key, 32)] = clean(value, 80)
	}
	id := make([]byte, 8)
	_, _ = rand.Read(id)
	action := Action{ID: hex.EncodeToString(id), MachineID: machineID, Action: name, State: "queued", At: now, By: user, Params: copied}
	computer.Actions = append(computer.Actions, action)
	return action, nil
}

// Lookup is one action of a computer, as it stands now.
func (r *Registry) Lookup(computerID, actionID string) (Action, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.prune(r.now())
	if computer := r.computers[computerID]; computer != nil {
		for _, action := range computer.Actions {
			if action.ID == actionID {
				return action, true
			}
		}
	}
	return Action{}, false
}

// Computer is one computer as an administrator sees it.
func (r *Registry) Computer(computerID string) (Computer, bool) {
	for _, computer := range r.List("", true) {
		if computer.ID == computerID {
			return computer, true
		}
	}
	return Computer{}, false
}
