package web

import (
	"context"
	"encoding/json"
	"net"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/agent/protocol"
	v8api "github.com/dapenginfo/server-panel-v4/internal/api"
	"github.com/dapenginfo/server-panel-v4/internal/blueprint"
	"github.com/dapenginfo/server-panel-v4/internal/duty"
	"github.com/dapenginfo/server-panel-v4/internal/hosts"
	"github.com/dapenginfo/server-panel-v4/internal/taskcenter"
)

// wireBlueprints makes the blueprint runner (design B). Its API caller and
// host reader need the server; startBlueprints adds them.
func wireBlueprints(services *Services) {
	if services.Blueprints != nil {
		return
	}
	var store blueprint.Store = blueprint.NewMemoryStore()
	if services.Database != nil {
		store = blueprint.NewSQLStore(services.Database)
	}
	services.Blueprints = &blueprint.Runner{Catalog: blueprint.Builtin(), Store: store}
}

// startBlueprints connects the runner to the panel: every step calls the
// panel's own routes as the person who started the run, runs show in the
// task center and the duty feed, a run stopped by a restart is recovered,
// and waiting certificates are retried every hour.
func (s *Server) startBlueprints() {
	runner := s.services.Blueprints
	if runner == nil {
		return
	}
	if runner.Caller == nil {
		runner.Caller = func(userID, runID string) blueprint.Caller {
			return func(ctx context.Context, method, path string, body any) (blueprint.Response, error) {
				return s.blueprintCall(ctx, userID, runID, method, path, body)
			}
		}
	}
	if runner.Facts == nil {
		runner.Facts = s.blueprintFacts
	}
	tasks := s.services.TaskCenter
	previous := runner.Changed
	runner.Changed = func(run blueprint.Run) {
		if previous != nil {
			previous(run)
		}
		if tasks != nil {
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			_, _ = tasks.SyncMirror(ctx, blueprintTask(run))
			cancel()
		}
		if feed := s.services.Duty; feed != nil && !run.Active() {
			feed.Invalidate()
		}
	}
	if tasks != nil {
		tasks.RegisterSourceAdapter(taskcenter.SourceBlueprint, blueprintTaskAdapter{runner: runner})
	}
	if s.services.Database == nil {
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
		_ = runner.Recover(ctx)
		cancel()
		ticker := time.NewTicker(time.Hour)
		defer ticker.Stop()
		for {
			select {
			case <-s.runtimeShutdown:
				return
			case <-ticker.C:
				ctx, cancel := context.WithTimeout(context.Background(), 30*time.Minute)
				runner.Later(ctx)
				cancel()
			}
		}
	}()
}

func (s *Server) blueprintCall(ctx context.Context, userID, runID, method, path string, body any) (blueprint.Response, error) {
	var raw []byte
	if body != nil {
		encoded, err := json.Marshal(body)
		if err != nil {
			return blueprint.Response{}, err
		}
		raw = encoded
	}
	target, query := path, url.Values(nil)
	if index := strings.IndexByte(path, '?'); index >= 0 {
		target = path[:index]
		query, _ = url.ParseQuery(path[index+1:])
	}
	status, out, err := s.CallAPIVia(ctx, "blueprint "+runID, userID, method, target, query, raw)
	if err != nil {
		return blueprint.Response{}, err
	}
	response := blueprint.Response{Status: status, Body: map[string]any{}}
	_ = json.Unmarshal(out, &response.Body)
	return response, nil
}

func (s *Server) blueprintGet(ctx context.Context, userID, path string) map[string]any {
	response, err := s.blueprintCall(ctx, userID, "plan", "GET", path, nil)
	if err != nil || !response.OK() {
		return nil
	}
	return response.Body
}

// blueprintFacts reads the host as the person sees it, for the checks.
// Reads only: GET routes (no audit rows) and the read-only list commands.
func (s *Server) blueprintFacts(ctx context.Context, userID, hostID string, values blueprint.Values) (blueprint.Facts, error) {
	facts := blueprint.Facts{Installed: map[string]bool{}, Sites: map[string]bool{}, Databases: map[string]bool{}, DBUsers: map[string]bool{}, PortOwners: map[int]string{}, MarketApps: map[string]bool{}, Nginx: "missing"}
	if s.services.Auth == nil || s.services.Hosts == nil {
		return facts, nil
	}
	account, err := s.services.Auth.User(ctx, userID)
	if err != nil {
		return facts, err
	}
	user := hosts.User{ID: account.ID, Role: account.Role}
	facts.Admin = account.Role == "admin"
	host, err := s.services.Hosts.AuthorizeHost(user, hostID)
	if err != nil {
		return facts, nil
	}
	facts.AccessFull = account.Role != "readonly" && hosts.RequireLevel(s.services.Hosts, user, hostID, hosts.LevelOperate) == nil
	system := strings.ToLower(host.OS)
	facts.Linux = !strings.Contains(system, "windows")
	for _, known := range []string{"ubuntu", "debian", "centos", "rocky", "alma", "rhel", "red hat", "opencloudos", "anolis", "fedora", "linux"} {
		if strings.Contains(system, known) {
			facts.Supported = known != "linux"
			break
		}
	}
	if operations := s.services.Operations; operations != nil {
		short, cancel := context.WithTimeout(ctx, 20*time.Second)
		if result, err := operations.Run(short, user, hostID, protocol.OperationRequest{Area: "ports", Action: "list"}); err == nil {
			facts.Online = true
			facts.PortOwners = listeningPorts(result.Output)
		}
		if result, err := operations.Run(short, user, hostID, protocol.OperationRequest{Area: "website", Action: "list"}); err == nil {
			for _, line := range strings.Split(result.Output, "\n") {
				if fields := strings.Split(line, "\t"); len(fields) > 1 && fields[0] == "site" {
					facts.Sites[strings.ToLower(fields[1])] = true
				}
			}
		}
		cancel()
	}
	if body := s.blueprintGet(ctx, userID, "/api/v8/software/installed?hostId="+url.QueryEscape(hostID)); body != nil {
		items, _ := body["installed"].([]any)
		for _, item := range items {
			if entry, ok := item.(map[string]any); ok && entry["installed"] == true {
				id, _ := entry["id"].(string)
				facts.Installed[id] = true
			}
		}
	}
	if facts.Installed["nginx"] {
		facts.Nginx = "installed"
	} else if owner := facts.PortOwners[80]; owner == "nginx" {
		// Nginx listens but the panel does not know it as installed.
		facts.Nginx = "foreign"
	}
	if strings.Contains(facts.PortOwners[80], "nginx") {
		facts.PortOwners[80] = "nginx"
	}
	if strings.Contains(facts.PortOwners[443], "nginx") {
		facts.PortOwners[443] = "nginx"
	}
	base := "/api/v8/hosts/" + url.PathEscape(hostID)
	if body := s.blueprintGet(ctx, userID, base+"/market/installed"); body != nil {
		items, _ := body["installed"].([]any)
		for _, item := range items {
			if entry, ok := item.(map[string]any); ok {
				for _, key := range []string{"appId", "id"} {
					if id, _ := entry[key].(string); id != "" {
						facts.MarketApps[id] = true
					}
				}
			}
		}
	}
	if body := s.blueprintGet(ctx, userID, base+"/database/connection?engine=mysql"); body != nil {
		if connection, ok := body["connection"].(map[string]any); ok {
			facts.DBCred, _ = connection["credentialId"].(string)
			facts.DBConnected, facts.DBEngine = facts.DBCred != "", "mysql"
		}
	}
	if facts.DBConnected {
		query := "?engine=mysql&credentialId=" + url.QueryEscape(facts.DBCred)
		facts.Databases = namesIn(s.blueprintGet(ctx, userID, base+"/database/databases"+query), "databases", "name", "database")
		facts.DBUsers = namesIn(s.blueprintGet(ctx, userID, base+"/database/users"+query), "users", "user", "name")
	}
	if body := s.blueprintGet(ctx, userID, base+"/monitor/current"); body != nil {
		if sample, ok := body["sample"].(map[string]any); ok {
			total, _ := sample["diskTotalBytes"].(float64)
			used, _ := sample["diskUsedBytes"].(float64)
			if total > used && total > 0 {
				facts.DiskFreeMB = int64((total - used) / 1024 / 1024)
			}
		}
	}
	if domain := values["domain"]; domain != "" {
		facts.Resolves = resolvesTo(ctx, domain, host.Address)
	}
	return facts, nil
}

// namesIn collects names from a database list answer, whatever its shape
// (rows of objects or of plain names).
func namesIn(body map[string]any, keys ...string) map[string]bool {
	out := map[string]bool{}
	if body == nil {
		return out
	}
	response, _ := body["response"].(map[string]any)
	var collect func(value any)
	collect = func(value any) {
		switch typed := value.(type) {
		case []any:
			for _, item := range typed {
				collect(item)
			}
		case string:
			out[typed] = true
		case map[string]any:
			for _, key := range keys {
				if name, ok := typed[key].(string); ok && name != "" {
					out[name] = true
				}
			}
		}
	}
	for _, key := range keys[:1] {
		collect(response[key])
	}
	if items, ok := response["items"]; ok {
		collect(items)
	}
	return out
}

// listeningPorts reads `ss -tulpen`: port → process.
func listeningPorts(output string) map[int]string {
	out := map[int]string{}
	for _, line := range strings.Split(output, "\n") {
		fields := strings.Fields(line)
		if len(fields) < 5 || !strings.HasPrefix(fields[0], "tcp") || fields[1] != "LISTEN" {
			continue
		}
		local := fields[4]
		port, err := strconv.Atoi(local[strings.LastIndexByte(local, ':')+1:])
		if err != nil {
			continue
		}
		owner := "?"
		if start := strings.Index(line, `(("`); start >= 0 {
			rest := line[start+3:]
			if end := strings.IndexByte(rest, '"'); end > 0 {
				owner = rest[:end]
			}
		}
		if out[port] == "" || out[port] == "?" {
			out[port] = owner
		}
	}
	return out
}

func resolvesTo(ctx context.Context, domain, address string) bool {
	short, cancel := context.WithTimeout(ctx, 4*time.Second)
	defer cancel()
	found, err := net.DefaultResolver.LookupHost(short, domain)
	if err != nil {
		return false
	}
	targets := map[string]bool{address: true}
	if net.ParseIP(address) == nil {
		if resolved, err := net.DefaultResolver.LookupHost(short, address); err == nil {
			for _, ip := range resolved {
				targets[ip] = true
			}
		}
	}
	for _, ip := range found {
		if targets[ip] {
			return true
		}
	}
	return false
}

func blueprintSubject(run blueprint.Run) string {
	for _, key := range []string{"domain", "database", "app"} {
		if value := run.Values[key]; value != "" {
			return run.Name.Zh + " · " + value
		}
	}
	return run.Name.Zh
}

func blueprintTask(run blueprint.Run) taskcenter.Task {
	status := taskcenter.Running
	failure := ""
	switch run.Status {
	case blueprint.RunSucceeded, blueprint.RunUndone:
		status = taskcenter.Success
	case blueprint.RunFailed:
		status, failure = taskcenter.Failed, run.Error
	case blueprint.RunDecide:
		status, failure = taskcenter.Interrupted, run.Error
	}
	message := ""
	for _, step := range run.Steps {
		if step.Status == blueprint.StepRunning || step.Status == blueprint.StepFailed {
			message = step.Title.Zh
		}
	}
	if run.Status == blueprint.RunUndone {
		message = "已撤销 Undone"
	}
	return taskcenter.Task{ID: v8api.BlueprintTaskID(run.ID), UserID: run.UserID, HostID: run.HostID, Source: taskcenter.SourceBlueprint, SourceID: run.ID, Name: blueprintSubject(run), Status: status, Progress: run.Progress(), Message: message, ErrorMessage: failure}
}

type blueprintTaskAdapter struct{ runner *blueprint.Runner }

func (a blueprintTaskAdapter) Cancel(context.Context, taskcenter.Task) (taskcenter.Task, error) {
	return taskcenter.Task{}, taskcenter.ErrNotCancellable
}

// Retry continues the run from the step it stopped at.
func (a blueprintTaskAdapter) Retry(ctx context.Context, actor hosts.User, previous, _ taskcenter.Task) (taskcenter.Task, error) {
	run, err := a.runner.Retry(ctx, blueprint.Actor{ID: actor.ID, Admin: actor.Role == "admin"}, previous.SourceID)
	if err != nil {
		return taskcenter.Task{}, err
	}
	return blueprintTask(run), nil
}

// RecoverInterrupted: the runner recovers its own runs; the entry takes
// the run's state.
func (a blueprintTaskAdapter) RecoverInterrupted(ctx context.Context, _ hosts.User, item taskcenter.Task) (taskcenter.Task, error) {
	run, err := a.runner.Store.Get(ctx, item.SourceID)
	if err != nil {
		return taskcenter.Task{ID: item.ID, UserID: item.UserID, Source: item.Source, SourceID: item.SourceID, Name: item.Name, Status: taskcenter.Interrupted, Progress: -1, Message: "任务在系统重启期间中断"}, nil
	}
	return blueprintTask(run), nil
}

// blueprintItems: runs that wait for a person (failed or cut by a restart,
// last 7 days), runs that finished (24 hours) and certificates issued after
// the run (24 hours).
func blueprintItems(ctx context.Context, runner *blueprint.Runner, name func(string) string, now time.Time) ([]duty.Item, error) {
	runs, err := runner.Store.List(ctx, blueprint.Filter{Limit: 200})
	if err != nil {
		return nil, err
	}
	out := []duty.Item{}
	for _, run := range runs {
		if now.Sub(run.UpdatedAt) > 7*24*time.Hour {
			continue
		}
		params := map[string]string{"name": blueprintSubject(run), "host": name(run.HostID), "error": run.Error}
		ref := duty.Ref{Type: "task", ID: v8api.BlueprintTaskID(run.ID), HostID: run.HostID, Path: "/tasks?task=" + url.QueryEscape(v8api.BlueprintTaskID(run.ID))}
		switch {
		case run.Status == blueprint.RunFailed || run.Status == blueprint.RunDecide:
			item := duty.New(duty.GroupDecide, duty.KindBlueprintStuck, "blueprint:"+run.ID, params)
			item.Level, item.Ref, item.At, item.Actor = "warning", ref, run.UpdatedAt, run.UserID
			out = append(out, item)
		case run.Status == blueprint.RunSucceeded && now.Sub(run.UpdatedAt) <= 24*time.Hour && run.Out["cert.lateAt"] == "":
			item := duty.New(duty.GroupHandled, duty.KindBlueprintDone, "blueprint:"+run.ID, params)
			item.Ref, item.At, item.Actor = ref, run.UpdatedAt, run.UserID
			out = append(out, item)
		}
		if late, err := time.Parse(time.RFC3339, run.Out["cert.lateAt"]); err == nil && now.Sub(late) <= 24*time.Hour {
			item := duty.New(duty.GroupHandled, duty.KindCertCompleted, "blueprint-cert:"+run.ID, map[string]string{"domain": run.Values["domain"], "host": name(run.HostID)})
			item.Ref, item.At = ref, late
			out = append(out, item)
		}
	}
	return out, nil
}

// blueprintLaunches puts each delivered blueprint on its host's story line
// (design B): the name, what it delivered first (usually the address) and a
// link to the run with its full delivery sheet.
func blueprintLaunches(services *Services) func(ctx context.Context, hostID string, since, until time.Time) []v8api.TimelineItem {
	return func(ctx context.Context, hostID string, since, until time.Time) []v8api.TimelineItem {
		if services.Blueprints == nil || services.Blueprints.Store == nil {
			return nil
		}
		runs, err := services.Blueprints.Store.List(ctx, blueprint.Filter{HostID: hostID, Status: blueprint.RunSucceeded, Limit: 50})
		if err != nil {
			return nil
		}
		out := []v8api.TimelineItem{}
		for _, run := range runs {
			if run.HostID != hostID || run.Status != blueprint.RunSucceeded || run.UpdatedAt.Before(since) || run.UpdatedAt.After(until) {
				continue
			}
			item := v8api.TimelineItem{At: run.UpdatedAt, Kind: "launch", Title: blueprintSubject(run), TitleEn: blueprintSubjectEn(run), ID: v8api.BlueprintTaskID(run.ID), HostID: hostID}
			for _, line := range run.Sheet {
				if value := strings.TrimSpace(nonEmptyText(line.Link, line.Value)); value != "" {
					item.Detail = value
					break
				}
			}
			out = append(out, item)
		}
		return out
	}
}

func blueprintSubjectEn(run blueprint.Run) string {
	name := nonEmptyText(run.Name.En, run.Name.Zh)
	for _, key := range []string{"domain", "database", "app"} {
		if value := run.Values[key]; value != "" {
			return name + " · " + value
		}
	}
	return name
}
