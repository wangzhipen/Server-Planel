package web

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"log"
	"sync"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/alerthub"
	"github.com/dapenginfo/server-panel-v4/internal/api/generated"
	"github.com/dapenginfo/server-panel-v4/internal/audit"
	"github.com/dapenginfo/server-panel-v4/internal/hostexec"
	"github.com/dapenginfo/server-panel-v4/internal/hosts"
	"github.com/dapenginfo/server-panel-v4/internal/hostwatch"
	"github.com/gin-gonic/gin"
)

const hostWatchKey = "alerts.watches"

var hostWatchUser = hosts.User{ID: "host-watch", Role: "admin"}

// hostWatch runs the checks of single services, processes, containers,
// scripts and logs (internal/hostwatch) once a minute.
type hostWatch struct {
	settings interface {
		GetJSON(context.Context, string, any) (bool, error)
		SetJSON(context.Context, string, any) error
	}
	hosts interface {
		AccessibleHosts(hosts.User) ([]hosts.Host, error)
	}
	exec  func(context.Context, hosts.User, string, string, time.Duration) (hostexec.Result, error)
	hub   *alerthub.Hub
	audit *audit.Service

	saving  sync.Mutex
	mu      sync.Mutex
	states  map[string]*hostwatch.State
	offsets map[string]int64
	// last is when a host was read, for the journal's window.
	last map[string]time.Time
}

func (w *hostWatch) run(stop <-chan struct{}) {
	timer := time.NewTimer(time.Minute)
	defer timer.Stop()
	for {
		select {
		case <-stop:
			return
		case <-timer.C:
		}
		started := time.Now()
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
		w.tick(ctx, started)
		cancel()
		timer.Reset(max(time.Minute-time.Since(started), 10*time.Second))
	}
}

func (w *hostWatch) list(ctx context.Context) ([]hostwatch.Watch, error) {
	items := []hostwatch.Watch{}
	_, err := w.settings.GetJSON(ctx, hostWatchKey, &items)
	if items == nil {
		items = []hostwatch.Watch{}
	}
	return items, err
}

func (w *hostWatch) tick(ctx context.Context, now time.Time) {
	items, err := w.list(ctx)
	if err != nil || len(items) == 0 {
		return
	}
	known, err := w.hosts.AccessibleHosts(hostWatchUser)
	if err != nil {
		log.Printf("host checks: list hosts: %v", err)
		return
	}
	byHost := map[string][]hostwatch.Watch{}
	for _, item := range items {
		if item.Enabled {
			byHost[item.HostID] = append(byHost[item.HostID], item)
		}
	}
	// A host that hangs must not hold up the others.
	slots := make(chan struct{}, 6)
	var group sync.WaitGroup
	for _, host := range known {
		list := byHost[host.ID]
		if !host.Enabled || len(list) == 0 {
			continue
		}
		group.Add(1)
		slots <- struct{}{}
		go func() {
			defer func() { <-slots; group.Done() }()
			w.checkHost(ctx, host, list, now)
		}()
	}
	group.Wait()
}

func (w *hostWatch) read(ctx context.Context, host hosts.Host, list []hostwatch.Watch, offsets map[string]int64, seconds int) (map[string]hostwatch.Reading, error) {
	commands := []hostwatch.Command{}
	if hostexec.IsWindows(host.OS) {
		for len(list) > 0 {
			part := list[:min(len(list), 20)]
			list = list[len(part):]
			commands = append(commands, hostwatch.Command{Text: hostwatch.WindowsCommand(part), Watches: part})
		}
	} else {
		commands = hostwatch.Commands(list, offsets, seconds)
	}
	out := map[string]hostwatch.Reading{}
	var failed error
	for _, command := range commands {
		result, err := w.exec(ctx, hostWatchUser, host.ID, command.Text, 90*time.Second)
		if err != nil {
			failed = err
			continue
		}
		for index, reading := range hostwatch.Parse(result.Output, command.Watches) {
			out[command.Watches[index].ID] = reading
		}
	}
	return out, failed
}

func (w *hostWatch) checkHost(ctx context.Context, host hosts.Host, list []hostwatch.Watch, now time.Time) {
	w.mu.Lock()
	offsets := map[string]int64{}
	for _, item := range list {
		if value, ok := w.offsets[item.ID]; ok {
			offsets[item.ID] = value
		}
	}
	seconds := 60
	if last, ok := w.last[host.ID]; ok {
		seconds = min(max(int(now.Sub(last).Seconds()+0.5), 10), 900)
	}
	w.mu.Unlock()
	// A host that does not answer keeps its states: the offline alert says so.
	readings, _ := w.read(ctx, host, list, offsets, seconds)
	for _, item := range list {
		reading, ok := readings[item.ID]
		if !ok || reading.Error == hostwatch.NoAnswer {
			continue
		}
		w.mu.Lock()
		w.last[host.ID] = now
		if reading.Offset >= 0 {
			w.offsets[item.ID] = reading.Offset
		}
		state := w.states[item.ID]
		if state == nil {
			state = &hostwatch.State{}
			w.states[item.ID] = state
		}
		firing := state.Apply(item, reading, now)
		last := state.Last
		w.mu.Unlock()
		// Silent while a problem is too young to report, so that a restart
		// of the panel does not resolve and raise it again.
		if firing || !hostwatch.Bad(item, last) {
			w.fire(ctx, host, item, last, firing)
		}
	}
}

func (w *hostWatch) fire(ctx context.Context, host hosts.Host, item hostwatch.Watch, reading hostwatch.Reading, firing bool) {
	if w.hub == nil {
		return
	}
	name := host.Name
	if name == "" {
		name = host.Address
	}
	zh, en := hostwatch.Sentence(item, reading)
	w.hub.Fire(ctx, alerthub.Signal{
		Source: "monitor", Key: "watch:" + item.ID, Level: item.Level, HostID: item.HostID, Resolved: !firing,
		Title: name + "：" + item.Name, Text: stamped(zh + "\n" + en),
	})
}

// forget closes what a removed or changed check raised.
func (w *hostWatch) forget(ctx context.Context, item hostwatch.Watch) {
	w.mu.Lock()
	delete(w.states, item.ID)
	delete(w.offsets, item.ID)
	w.mu.Unlock()
	host, err := w.host(item.HostID)
	if err != nil {
		host = hosts.Host{ID: item.HostID, Name: item.HostID}
	}
	w.fire(ctx, host, item, hostwatch.Reading{}, false)
}

type hostWatchView struct {
	hostwatch.Watch
	State  string             `json:"state"` // ok | bad | firing | unknown
	Last   *hostwatch.Reading `json:"last,omitempty"`
	LastAt string             `json:"lastAt,omitempty"`
}

func (w *hostWatch) view(items []hostwatch.Watch) []hostWatchView {
	w.mu.Lock()
	defer w.mu.Unlock()
	out := make([]hostWatchView, 0, len(items))
	for _, item := range items {
		view := hostWatchView{Watch: item, State: "unknown"}
		if state := w.states[item.ID]; item.Enabled && state != nil && !state.LastAt.IsZero() {
			last := state.Last
			view.State, view.Last, view.LastAt = "ok", &last, state.LastAt.UTC().Format(time.RFC3339)
			if state.Firing {
				view.State = "firing"
			} else if hostwatch.Bad(item, last) {
				view.State = "bad"
			}
		}
		out = append(out, view)
	}
	return out
}

func registerHostWatchRoutes(group *gin.RouterGroup, w *hostWatch) {
	group.POST(generated.GinPath("alerts.center.watches"), w.handle)
}

func (w *hostWatch) handle(c *gin.Context) {
	var input struct {
		Action string          `json:"action"`
		ID     string          `json:"id"`
		Watch  hostwatch.Watch `json:"watch"`
	}
	principal, ok := adminInput(c, w.settings != nil, &input)
	if !ok {
		return
	}
	ctx := c.Request.Context()
	out := gin.H{}
	var items []hostwatch.Watch
	var err error
	switch input.Action {
	case "list":
		items, err = w.list(ctx)
	case "save":
		items, err = w.save(ctx, &input.Watch)
	case "delete":
		items, err = w.remove(ctx, input.ID, &input.Watch)
	case "test":
		var reading hostwatch.Reading
		if reading, err = w.test(ctx, input.Watch); err == nil {
			out["reading"], out["state"] = reading, "ok"
			if hostwatch.Bad(input.Watch, reading) {
				out["state"] = "bad"
			}
			items, err = w.list(ctx)
		}
	default:
		err = userProblem("invalid action")
	}
	if errors.Is(err, hostwatch.ErrInvalid) {
		err = userProblem(err.Error())
	}
	if input.Action == "save" || input.Action == "delete" {
		recordAdmin(c, w.audit, principal, "alert.watch."+input.Action, input.Watch.HostID, input.Watch.Name, err)
	}
	if err == nil {
		out["watches"] = w.view(items)
	}
	answer(c, out, err)
}

func (w *hostWatch) host(id string) (hosts.Host, error) {
	known, err := w.hosts.AccessibleHosts(hostWatchUser)
	if err != nil {
		return hosts.Host{}, err
	}
	for _, host := range known {
		if host.ID == id {
			return host, nil
		}
	}
	return hosts.Host{}, userProblem("请选择主机")
}

func (w *hostWatch) save(ctx context.Context, item *hostwatch.Watch) ([]hostwatch.Watch, error) {
	w.saving.Lock()
	defer w.saving.Unlock()
	host, err := w.host(item.HostID)
	if err != nil {
		return nil, err
	}
	if *item, err = hostwatch.Normalize(*item, hostexec.IsWindows(host.OS)); err != nil {
		return nil, err
	}
	items, err := w.list(ctx)
	if err != nil {
		return nil, err
	}
	same, at := 0, -1
	for index, existing := range items {
		if item.ID != "" && existing.ID == item.ID {
			at = index
		} else if existing.HostID == item.HostID {
			same++
		}
	}
	if same >= hostwatch.MaxPerHost {
		return nil, userProblem("每台主机最多 40 个检查")
	}
	var before *hostwatch.Watch
	if at >= 0 {
		old := items[at]
		before, items[at] = &old, *item
	} else {
		if len(items) >= hostwatch.MaxWatches {
			return nil, userProblem("最多 200 个检查")
		}
		raw := make([]byte, 8)
		_, _ = rand.Read(raw)
		item.ID = hex.EncodeToString(raw)
		items = append(items, *item)
	}
	if err = w.settings.SetJSON(ctx, hostWatchKey, items); err != nil {
		return nil, err
	}
	if before != nil && *before != *item {
		w.forget(ctx, *before)
	}
	return items, nil
}

func (w *hostWatch) remove(ctx context.Context, id string, removed *hostwatch.Watch) ([]hostwatch.Watch, error) {
	w.saving.Lock()
	defer w.saving.Unlock()
	items, err := w.list(ctx)
	if err != nil {
		return nil, err
	}
	kept := []hostwatch.Watch{}
	found := false
	for _, item := range items {
		if item.ID == id {
			*removed, found = item, true
			continue
		}
		kept = append(kept, item)
	}
	if !found {
		return kept, nil
	}
	if err = w.settings.SetJSON(ctx, hostWatchKey, kept); err != nil {
		return nil, err
	}
	w.forget(ctx, *removed)
	return kept, nil
}

// test reads a check once without storing it. A log check looks at the last
// hour of a unit, or the last 4 MB of a file, so there is something to see.
func (w *hostWatch) test(ctx context.Context, item hostwatch.Watch) (hostwatch.Reading, error) {
	host, err := w.host(item.HostID)
	if err != nil {
		return hostwatch.Reading{}, err
	}
	if item, err = hostwatch.Normalize(item, hostexec.IsWindows(host.OS)); err != nil {
		return hostwatch.Reading{}, err
	}
	item.ID = "test"
	readings, err := w.read(ctx, host, []hostwatch.Watch{item}, map[string]int64{"test": 0}, 3600)
	if err != nil {
		return hostwatch.Reading{}, err
	}
	reading := readings["test"]
	if reading.Error == hostwatch.NoAnswer {
		return reading, errors.New("主机没有返回检查结果")
	}
	return reading, nil
}
