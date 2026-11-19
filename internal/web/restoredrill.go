package web

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"path"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/agent/protocol"
	"github.com/dapenginfo/server-panel-v4/internal/audit"
	"github.com/dapenginfo/server-panel-v4/internal/backupcenter"
	deploymentruntime "github.com/dapenginfo/server-panel-v4/internal/deployment"
	"github.com/dapenginfo/server-panel-v4/internal/duty"
	"github.com/dapenginfo/server-panel-v4/internal/hosts"
	"github.com/dapenginfo/server-panel-v4/internal/restoredrill"
	"github.com/dapenginfo/server-panel-v4/internal/taskcenter"
	"github.com/dapenginfo/server-panel-v4/internal/vmlab"
	"github.com/dapenginfo/server-panel-v4/internal/vmlabdesktop"
	"golang.org/x/crypto/ssh"
)

// Restore drills into a throwaway machine (design V). The runner lives in
// internal/restoredrill; this file gives it the panel: the server's KVM lab
// and the desktop clients' labs as sandboxes, commands and file copies on
// the drill machine, the task center, the duty feed and the audit trail.

// drillHostSet holds the hosts that are drill machines: they raise no
// alert, leave the default host list and take no licence seat. A drill
// that is making its machine holds one seat open for the Agent that is
// about to register (it is not a drill host until it has).
type drillHostSet struct {
	mu   sync.Mutex
	ids  map[string]bool
	open map[string]bool
}

var drillHosts = &drillHostSet{ids: map[string]bool{}, open: map[string]bool{}}

// expect holds a seat for drillID's machine until the returned func runs.
func (d *drillHostSet) expect(drillID string) func() {
	d.mu.Lock()
	d.open[drillID] = true
	d.mu.Unlock()
	return func() {
		d.mu.Lock()
		delete(d.open, drillID)
		d.mu.Unlock()
	}
}

// takeSeat uses a held seat, at most once per drill.
func (d *drillHostSet) takeSeat() bool {
	d.mu.Lock()
	defer d.mu.Unlock()
	for id := range d.open {
		delete(d.open, id)
		return true
	}
	return false
}

// licensedAgents counts the Agents that take a licence seat: every Agent
// but the drill machines'.
func (s *Server) licensedAgents(ctx context.Context) (int, error) {
	rows, err := s.services.Database.QueryContext(ctx, "SELECT host_id FROM agents")
	if err != nil {
		return 0, err
	}
	defer rows.Close()
	count := 0
	for rows.Next() {
		var hostID string
		if err := rows.Scan(&hostID); err != nil {
			return 0, err
		}
		if !drillHosts.has(hostID) {
			count++
		}
	}
	return count, rows.Err()
}

func (d *drillHostSet) add(id string) {
	if id == "" {
		return
	}
	d.mu.Lock()
	d.ids[id] = true
	d.mu.Unlock()
}

func (d *drillHostSet) remove(id string) {
	d.mu.Lock()
	delete(d.ids, id)
	d.mu.Unlock()
}

func (d *drillHostSet) has(id string) bool {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.ids[id]
}

// wireDrills moves the drill reports into their table; runs before the
// duty feed is made so it can read them.
func wireDrills(services *Services) {
	center := services.BackupCenter
	if center == nil || services.Drills != nil {
		return
	}
	if services.Database != nil && center.DrillStore == nil {
		center.DrillStore = backupcenter.NewSQLDrillStore(services.Database)
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		if moved, err := center.MoveDrillsToStore(ctx); err == nil && moved > 0 {
			fmt.Printf("restore drills: moved %d reports into backup_drills\n", moved)
		}
		cancel()
	}
	services.Drills = &restoredrill.Runner{Backups: restoredrill.Center{Service: center}}
}

// startDrills connects the runner to the panel once the server exists.
func (s *Server) startDrills() {
	runner := s.services.Drills
	if runner == nil {
		return
	}
	panel := &drillPanel{server: s, files: &deploymentruntime.AgentFileWorkspace{Sessions: s.services.AgentSessions, Tunnel: s.services.AgentTunnel}}
	runner.Panel = panel
	runner.Sandboxes = s.drillSandboxes
	runner.Forget = s.forgetDrillHost
	tasks := s.services.TaskCenter
	runner.Changed = func(drill backupcenter.Drill) {
		if drill.Guest != nil && drill.Guest.HostID != "" {
			drillHosts.add(drill.Guest.HostID)
		}
		if tasks != nil && drill.Mode == backupcenter.DrillModeVM && drill.Status != backupcenter.DrillSkipped {
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			_, _ = tasks.SyncMirror(ctx, drillTask(drill))
			cancel()
		}
		if feed := s.services.Duty; feed != nil && drill.Finished() {
			feed.Invalidate()
		}
	}
	runner.Audit = func(ctx context.Context, actor hosts.User, action string, drill backupcenter.Drill) {
		outcome := "accepted"
		if action == "backup.drill.finish" {
			outcome = string(drill.Status)
		}
		message := drill.Artifact
		if drill.Sandbox != "" {
			message += " @ " + drill.Sandbox
		}
		audit.RecordBestEffort(ctx, s.services.Audit, audit.Event{UserID: actor.ID, Role: actor.Role, Action: action, Target: drill.PolicyID, Outcome: outcome, Message: strings.TrimSpace(drill.ID + " " + message)})
	}
	if tasks != nil {
		tasks.RegisterSourceAdapter(taskcenter.SourceDrill, drillTaskAdapter{runner: runner, center: s.services.BackupCenter})
	}
	if s.services.Database == nil {
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Minute)
		if drills, err := s.services.BackupCenter.RecentDrills(ctx, "", 200); err == nil {
			for _, drill := range drills {
				if drill.Guest != nil {
					drillHosts.add(drill.Guest.HostID)
				}
			}
		}
		// Clients report again within seconds of a restart; give them time
		// before a stranded client machine counts as unreachable.
		select {
		case <-s.runtimeShutdown:
			cancel()
			return
		case <-time.After(time.Minute):
		}
		runner.Recover(ctx, s.drillActor)
		cancel()
		ticker := time.NewTicker(time.Hour)
		defer ticker.Stop()
		for {
			select {
			case <-s.runtimeShutdown:
				return
			case <-ticker.C:
				if admin, ok := s.firstAdmin(); ok {
					runner.RunDue(context.Background(), admin)
				}
			}
		}
	}()
}

// drillActor is the person a drill runs as (who started it); a scheduled
// drill runs as the first administrator.
func (s *Server) drillActor(userID string) hosts.User {
	if s.services.Auth != nil && userID != "" {
		if account, err := s.services.Auth.User(context.Background(), userID); err == nil && account.Role == "admin" {
			return hosts.User{ID: account.ID, Role: account.Role}
		}
	}
	admin, _ := s.firstAdmin()
	return admin
}

func (s *Server) firstAdmin() (hosts.User, bool) {
	if s.services.Auth == nil {
		return hosts.User{}, false
	}
	users, err := s.services.Auth.ListUsers(context.Background())
	if err != nil {
		return hosts.User{}, false
	}
	sort.SliceStable(users, func(i, j int) bool { return users[i].CreatedAt < users[j].CreatedAt })
	for _, user := range users {
		if user.Role == "admin" && (user.Status == "" || user.Status == "active") {
			return hosts.User{ID: user.ID, Role: "admin"}, true
		}
	}
	return hosts.User{}, false
}

// drillSandboxes: the server's KVM lab when it runs here, and every desktop
// client that reported its lab.
func (s *Server) drillSandboxes(ctx context.Context) []restoredrill.Sandbox {
	out := []restoredrill.Sandbox{}
	if lab := s.services.VMLab; lab != nil && lab.Executor != nil && lab.Repository != nil {
		out = append(out, &serverSandbox{server: s})
	}
	for _, computer := range vmlabDesktops.List("", true) {
		if computer.Online && (computer.LabReady || len(computer.Machines) > 0) {
			out = append(out, &clientSandbox{server: s, computerID: computer.ID})
		}
	}
	return out
}

// ---- the server's KVM lab ----

type serverSandbox struct{ server *Server }

const serverSandboxID = "server"

func (b *serverSandbox) lab() *vmlab.Service { return b.server.services.VMLab }

func (b *serverSandbox) Info(ctx context.Context) restoredrill.SandboxInfo {
	info := restoredrill.SandboxInfo{ID: serverSandboxID, Kind: "server", Name: "服务器 KVM", Families: []string{"debian"}}
	imported := false
	for _, image := range b.lab().ListImages() {
		imported = imported || (image.ID == vmlab.UbuntuMinimalImageID && image.Imported)
	}
	if !imported {
		info.Reason, info.Detail = restoredrill.SkipNoTemplate, vmlab.UbuntuMinimalImageID
		return info
	}
	if _, err := b.network(ctx); err != nil {
		info.Reason, info.Detail = restoredrill.SkipNoSandbox, "没有可用的实验室网络"
		return info
	}
	if _, _, err := b.lab().Capacity(ctx); err != nil {
		info.Reason, info.Detail = restoredrill.SkipNoSandbox, "KVM 实验室不可用"
		return info
	}
	info.Ready = true
	return info
}

func (b *serverSandbox) network(ctx context.Context) (string, error) {
	networks, err := b.lab().ListNetworks(ctx)
	if err != nil {
		return "", err
	}
	for _, network := range networks {
		if network.State != "disabled" && network.ID == vmlab.DefaultNetwork().ID {
			return network.ID, nil
		}
	}
	for _, network := range networks {
		if network.State != "disabled" {
			return network.ID, nil
		}
	}
	return "", vmlab.ErrNotFound
}

func (b *serverSandbox) request(drillID, networkID, credentialID string, need restoredrill.Need) vmlab.CreateRequest {
	memory := need.MemoryMB
	if memory < 1024 {
		memory = 2048
	}
	disk := need.DiskGB
	if disk < 20 {
		disk = 20
	}
	return vmlab.CreateRequest{IdempotencyKey: drillID, Name: drillID, ImageID: vmlab.UbuntuMinimalImageID, VCPU: 2,
		MemoryBytes: uint64(memory) * vmlab.MiB, SystemDiskBytes: uint64(disk) * vmlab.GiB, NetworkID: networkID,
		CredentialID: credentialID, Username: "drill"}
}

func (b *serverSandbox) Fit(ctx context.Context, need restoredrill.Need) (string, string) {
	if need.Family != "debian" {
		return restoredrill.SkipNoTemplate, need.Family
	}
	capacity, _, err := b.lab().Capacity(ctx)
	if err != nil {
		return restoredrill.SkipNoSandbox, "KVM 实验室不可用"
	}
	request := b.request("drill-fit00", "fit", "fit", need)
	if err := capacity.CanReserve(request); err != nil {
		return restoredrill.SkipCapacity, fmt.Sprintf("%d MB 内存、%d GB 磁盘", request.MemoryBytes/vmlab.MiB, request.SystemDiskBytes/vmlab.GiB)
	}
	return "", ""
}

// Create makes the machine with a login key of its own (a credential that
// lives as long as the drill) and waits until the panel reaches it.
func (b *serverSandbox) Create(ctx context.Context, actor hosts.User, drillID string, need restoredrill.Need) (backupcenter.DrillGuest, error) {
	defer drillHosts.expect(drillID)()
	guest := backupcenter.DrillGuest{Sandbox: serverSandboxID, Name: drillID}
	credentials := b.server.services.Credentials
	if credentials == nil {
		return guest, errors.New("凭据服务不可用")
	}
	networkID, err := b.network(ctx)
	if err != nil {
		return guest, errors.New("没有可用的实验室网络")
	}
	privateKey, err := newDrillKey()
	if err != nil {
		return guest, err
	}
	guest.Credential = "cred-" + drillID
	if _, err := credentials.StoreOwned(actor.ID, guest.Credential, "drill", "", privateKey); err != nil {
		return guest, fmt.Errorf("无法保存演练登录密钥：%w", err)
	}
	_, instance, err := b.lab().StartCreate(ctx, actor, b.request(drillID, networkID, guest.Credential, need))
	if instance.ID != "" {
		guest.Ref = instance.ID
	}
	if err != nil {
		if guest.Ref == "" {
			// Nothing was made: the key goes now.
			_ = credentials.Delete(guest.Credential)
			guest.Credential = ""
		}
		return guest, err
	}
	for {
		current, found, err := b.instance(ctx, actor, instance.ID)
		if err != nil {
			return guest, err
		}
		if !found {
			return guest, errors.New("虚拟机记录消失了")
		}
		switch current.State {
		case vmlab.StateReady:
			if current.HostID != "" {
				guest.HostID = current.HostID
				drillHosts.add(current.HostID)
				return guest, nil
			}
		case vmlab.StateFailed, vmlab.StateOrphaned, vmlab.StateDeleted, vmlab.StateDeleting, vmlab.StateRetained:
			return guest, fmt.Errorf("虚拟机没有建好：%s", nonEmptyText(current.Reason, string(current.State)))
		}
		select {
		case <-ctx.Done():
			return guest, ctx.Err()
		case <-time.After(5 * time.Second):
		}
	}
}

func (b *serverSandbox) instance(ctx context.Context, actor hosts.User, id string) (vmlab.Instance, bool, error) {
	items, err := b.lab().ListInstances(ctx, actor)
	if err != nil {
		return vmlab.Instance{}, false, err
	}
	for _, item := range items {
		if item.ID == id {
			return item, true, nil
		}
	}
	return vmlab.Instance{}, false, nil
}

func (b *serverSandbox) Egress(ctx context.Context, actor hosts.User, guest backupcenter.DrillGuest, mode string, deny []string) (bool, error) {
	if err := b.lab().SetEgress(ctx, actor, guest.Ref, vmlab.EgressSpec{Mode: mode, Deny: ipv4Only(deny)}); err != nil {
		return true, fmt.Errorf("无法设置虚拟机出站规则：%w", err)
	}
	return true, nil
}

// Delete purges the machine (its disks too, not to a recycle bin) and its
// host record, then the login key. A machine still being made is waited for.
func (b *serverSandbox) Delete(ctx context.Context, actor hosts.User, guest backupcenter.DrillGuest) error {
	if guest.Ref != "" {
		var last error
		requested := false
		for ctx.Err() == nil {
			current, found, err := b.instance(ctx, actor, guest.Ref)
			if err != nil {
				last = err
			} else if !found || current.State == vmlab.StateDeleted {
				last = nil
				break
			} else if current.State != vmlab.StateDeleting && (!requested || current.State != vmlab.StateReserved && current.State != vmlab.StateProvisioning) {
				key := "drill-clean:" + guest.Ref[:8] + ":" + strconv.FormatInt(time.Now().UnixNano(), 36)
				_, _, err := b.lab().StartDeleteOperation(ctx, actor, guest.Ref, vmlab.DeleteRequest{Mode: vmlab.DeletePurge, Confirm: true, IdempotencyKey: key})
				if errors.Is(err, vmlab.ErrNotFound) {
					last = nil
					break
				}
				if err == nil {
					requested = true
				}
				last = err
			}
			select {
			case <-ctx.Done():
			case <-time.After(5 * time.Second):
			}
		}
		if ctx.Err() != nil && last == nil {
			last = errors.New("删除虚拟机超时")
		}
		if last != nil {
			return last
		}
	}
	if guest.HostID != "" {
		drillHosts.remove(guest.HostID)
	}
	if guest.Credential != "" && b.server.services.Credentials != nil {
		_ = b.server.services.Credentials.Delete(guest.Credential)
	}
	return nil
}

func newDrillKey() (string, error) {
	_, privateKey, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		return "", err
	}
	block, err := ssh.MarshalPrivateKey(privateKey, "restore-drill")
	if err != nil {
		return "", err
	}
	return string(pem.EncodeToMemory(block)), nil
}

func ipv4Only(values []string) []string {
	out := []string{}
	for _, value := range values {
		if ip := net.ParseIP(value); ip != nil && ip.To4() != nil {
			out = append(out, ip.String())
		}
	}
	if len(out) > 200 {
		out = out[:200]
	}
	return out
}

func nonEmptyText(value, fallback string) string {
	if strings.TrimSpace(value) != "" {
		return value
	}
	return fallback
}

// ---- a desktop client's lab ----

type clientSandbox struct {
	server     *Server
	computerID string
}

func (b *clientSandbox) id() string { return "client:" + b.computerID }

func (b *clientSandbox) Info(context.Context) restoredrill.SandboxInfo {
	info := restoredrill.SandboxInfo{ID: b.id(), Kind: "client", Families: []string{"debian", "rhel"}}
	computer, ok := vmlabDesktops.Computer(b.computerID)
	if !ok || !computer.Online {
		info.Name, info.Reason, info.Detail = b.computerID, restoredrill.SkipNoSandbox, "电脑不在线"
		return info
	}
	info.Name = computer.Name
	switch {
	case !computer.LabReady:
		info.Reason, info.Detail = restoredrill.SkipNoSandbox, "客户端实验室没有就绪"
	case computer.OnBattery:
		info.Reason = restoredrill.SkipBattery
	default:
		info.Ready = true
		if !computer.DrillAllowed {
			info.Detail = "第一次使用时要在这台电脑上确认"
		}
	}
	return info
}

func (b *clientSandbox) Fit(_ context.Context, need restoredrill.Need) (string, string) {
	if need.Family != "debian" && need.Family != "rhel" {
		return restoredrill.SkipNoTemplate, need.Family
	}
	if need.DiskGB > 200 {
		return restoredrill.SkipCapacity, strconv.FormatInt(need.DiskGB, 10) + " GB"
	}
	return "", ""
}

// await follows one action until the client says how it went.
func (b *clientSandbox) await(ctx context.Context, actionID string) (vmlabdesktop.Action, error) {
	for {
		action, ok := vmlabDesktops.Lookup(b.computerID, actionID)
		if !ok {
			return action, errors.New("客户端没有回应")
		}
		switch action.State {
		case "done":
			return action, nil
		case "failed":
			return action, errors.New(clientDrillError(action.Error))
		}
		select {
		case <-ctx.Done():
			return action, ctx.Err()
		case <-time.After(2 * time.Second):
		}
	}
}

func clientDrillError(code string) string {
	switch code {
	case "denied":
		return "这台电脑没有允许面板创建演练虚拟机"
	case "battery":
		return "电脑正在用电池"
	case "no_template":
		return "客户端没有这个发行版的模板"
	case "the client did not answer in time":
		return "客户端没有及时回应"
	}
	return code
}

// Create asks the client to make the machine and waits until its Agent
// registers with the panel (the host is named after the drill).
func (b *clientSandbox) Create(ctx context.Context, actor hosts.User, drillID string, need restoredrill.Need) (backupcenter.DrillGuest, error) {
	defer drillHosts.expect(drillID)()
	guest := backupcenter.DrillGuest{Sandbox: b.id(), Name: drillID}
	started := time.Now()
	params := map[string]string{"drill": drillID, "family": need.Family, "cpus": "2",
		"memoryMb": strconv.FormatInt(max(need.MemoryMB, 1024), 10), "diskGb": strconv.FormatInt(max(need.DiskGB, 20), 10)}
	action, err := vmlabDesktops.QueueDrill(actor.ID, actor.Role == "admin", b.computerID, "", "drill.create", params)
	if err != nil {
		return guest, err
	}
	// From here a machine may exist even when the answer is lost: cleanup
	// looks for it by its drill mark.
	guest.Ref = "pending"
	done, err := b.await(ctx, action.ID)
	if done.Made != "" {
		guest.Ref = done.Made
	}
	if err != nil {
		return guest, err
	}
	for {
		if host, ok := b.server.drillHostNamed(drillID, started); ok {
			guest.HostID = host
			drillHosts.add(host)
			if hostexec := b.server.services.HostExec; hostexec != nil {
				if result, err := hostexec.RunRoot(ctx, actor, host, "true", 30*time.Second); err == nil && result.ExitCode == 0 {
					return guest, nil
				}
			}
		}
		select {
		case <-ctx.Done():
			return guest, fmt.Errorf("演练虚拟机的 Agent 没有上线：%w", ctx.Err())
		case <-time.After(5 * time.Second):
		}
	}
}

func (b *clientSandbox) Egress(context.Context, hosts.User, backupcenter.DrillGuest, string, []string) (bool, error) {
	return false, nil
}

// Delete removes every machine the drill made on the computer, then the
// host record (and its Agent) the machine registered.
func (b *clientSandbox) Delete(ctx context.Context, actor hosts.User, guest backupcenter.DrillGuest) error {
	deadline := time.Now().Add(3 * time.Minute)
	for {
		computer, ok := vmlabDesktops.Computer(b.computerID)
		if !ok || !computer.Online {
			return errors.New("电脑不在线，演练虚拟机还在上面")
		}
		removed := 0
		for _, machine := range computer.Machines {
			if machine.Drill == "" || machine.Drill != guest.Name {
				continue
			}
			action, err := vmlabDesktops.QueueDrill(actor.ID, actor.Role == "admin", b.computerID, machine.ID, "drill.delete", map[string]string{"drill": guest.Name})
			if err != nil {
				return err
			}
			if _, err := b.await(ctx, action.ID); err != nil {
				return err
			}
			removed++
		}
		// A machine the client was still making shows up in a later report.
		gone := guest.Ref != "pending" && !b.known(guest.Ref)
		if removed > 0 || guest.Ref == "" || gone || time.Now().After(deadline) {
			break
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(5 * time.Second):
		}
	}
	hostID := guest.HostID
	if hostID == "" {
		hostID, _ = b.server.drillHostNamed(guest.Name, time.Time{})
	}
	if hostID != "" {
		if err := b.server.removeDrillHost(ctx, actor, hostID); err != nil {
			return err
		}
		drillHosts.remove(hostID)
	}
	return nil
}

// known says whether the computer still lists a machine (a deleted one
// stays gone).
func (b *clientSandbox) known(machineID string) bool {
	computer, ok := vmlabDesktops.Computer(b.computerID)
	if !ok {
		return false
	}
	for _, machine := range computer.Machines {
		if machine.ID == machineID {
			return true
		}
	}
	return false
}

// drillHostNamed finds the Agent host a client drill machine registered.
func (s *Server) drillHostNamed(name string, since time.Time) (string, bool) {
	if s.services.Hosts == nil {
		return "", false
	}
	items, err := s.services.Hosts.AccessibleHosts(hosts.User{ID: "restore-drill", Role: "admin"})
	if err != nil {
		return "", false
	}
	for _, host := range items {
		if host.Name == name && strings.EqualFold(host.ConnectionMode, "agent") && !host.CreatedAt.Before(since.Add(-time.Minute)) {
			return host.ID, true
		}
	}
	return "", false
}

// drillCaller names the restore drill's in-process calls; re-auth lets it
// delete the drill machines' own host records.
const drillCaller = "restore drill"

// drillDeletesItsMachine says the request is the restore drill removing the
// host record of a machine it made: nothing there is worth keeping.
func drillDeletesItsMachine(request *http.Request) bool {
	if _, inProcess := aiCaller(request); !inProcess || callerVia(request) != drillCaller || request.Method != http.MethodDelete {
		return false
	}
	rest := strings.Trim(strings.TrimPrefix(request.URL.Path, "/api/v8/hosts/"), "/")
	return rest != "" && !strings.Contains(rest, "/") && drillHosts.has(rest)
}

// forgetDrillHost removes the host record of a drill whose sandbox is gone
// (the computer that held the machine is no longer known to the panel).
func (s *Server) forgetDrillHost(ctx context.Context, actor hosts.User, hostID, name string) error {
	if hostID == "" {
		hostID, _ = s.drillHostNamed(name, time.Time{})
	}
	if hostID == "" {
		return nil
	}
	if err := s.removeDrillHost(ctx, actor, hostID); err != nil {
		return err
	}
	drillHosts.remove(hostID)
	return nil
}

// removeDrillHost deletes a client drill machine's host record through the
// panel's own route, which also retires its Agent.
func (s *Server) removeDrillHost(ctx context.Context, actor hosts.User, hostID string) error {
	status, _, err := s.CallAPIVia(ctx, drillCaller, actor.ID, "DELETE", "/api/v8/hosts/"+url.PathEscape(hostID), nil, []byte(`{"confirm":true}`))
	if err != nil {
		return err
	}
	if status >= 300 && status != 404 {
		return fmt.Errorf("删除演练主机记录失败：HTTP %d", status)
	}
	return nil
}

// ---- what a drill does through the panel ----

type drillPanel struct {
	server *Server
	files  *deploymentruntime.AgentFileWorkspace
}

const (
	drillShortRun = 9 * time.Minute
	drillChunk    = 6000
)

// Shell runs a script as root on the drill machine. The script is copied
// in pieces (one command is at most 8 KB), then run as root (the direct
// login uses sudo). Long scripts run detached and are followed.
func (p *drillPanel) Shell(ctx context.Context, actor hosts.User, hostID, script string, timeout time.Duration) (string, int, error) {
	exec := p.server.services.HostExec
	if exec == nil {
		return "", -1, errors.New("命令执行不可用")
	}
	token := make([]byte, 6)
	_, _ = rand.Read(token)
	file := "/var/tmp/spdrill-" + hex.EncodeToString(token)
	encoded := base64.StdEncoding.EncodeToString([]byte(script))
	for offset := 0; offset < len(encoded); offset += drillChunk {
		end := min(offset+drillChunk, len(encoded))
		command := "printf %s " + encoded[offset:end] + " >> " + file + ".b64"
		if offset == 0 {
			command = "umask 077; printf %s " + encoded[offset:end] + " > " + file + ".b64"
		}
		if result, err := exec.RunRoot(ctx, actor, hostID, command, time.Minute); err != nil || result.ExitCode != 0 {
			if err == nil {
				err = fmt.Errorf("exit %d", result.ExitCode)
			}
			return "", -1, fmt.Errorf("无法把脚本写到演练虚拟机：%w", err)
		}
	}
	root := `if [ "$(id -u)" = 0 ]; then bash ` + file + `.sh; else sudo -n bash ` + file + `.sh; fi`
	prepare := "base64 -d " + file + ".b64 > " + file + ".sh && rm -f " + file + ".b64 && chmod 700 " + file + ".sh"
	if timeout <= drillShortRun {
		result, err := exec.RunRoot(ctx, actor, hostID, prepare+" && cd / && { "+root+"; }; rc=$?; rm -f "+file+".sh; exit $rc", timeout)
		return result.Output, result.ExitCode, err
	}
	start := prepare + " && cd / && (setsid nohup sh -c '" + strings.ReplaceAll(root, "'", `'"'"'`) + " > " + file + ".log 2>&1; echo $? > " + file + ".rc; rm -f " + file + ".sh' >/dev/null 2>&1 &) && echo STARTED"
	if result, err := exec.RunRoot(ctx, actor, hostID, start, time.Minute); err != nil || !strings.Contains(result.Output, "STARTED") {
		if err == nil {
			err = fmt.Errorf("exit %d: %s", result.ExitCode, strings.TrimSpace(result.Output))
		}
		return "", -1, err
	}
	deadline := time.Now().Add(timeout)
	check := "if [ -f " + file + ".rc ]; then echo \"__RC__ $(cat " + file + ".rc)\"; tail -c 4000 " + file + ".log; rm -f " + file + ".rc " + file + ".log; else echo __RUNNING__; fi"
	for {
		select {
		case <-ctx.Done():
			return "", -1, ctx.Err()
		case <-time.After(10 * time.Second):
		}
		result, err := exec.RunRoot(ctx, actor, hostID, check, time.Minute)
		if err == nil {
			output := result.Output
			if index := strings.Index(output, "__RC__ "); index >= 0 {
				rest := output[index+len("__RC__ "):]
				line, log, _ := strings.Cut(rest, "\n")
				code, convErr := strconv.Atoi(strings.TrimSpace(line))
				if convErr != nil {
					code = -1
				}
				return log, code, nil
			}
		}
		if time.Now().After(deadline) {
			return "", -1, context.DeadlineExceeded
		}
	}
}

// Push copies a panel file onto the drill machine: through the Agent into
// its staging folder, or over SFTP into the login's home.
func (p *drillPanel) Push(ctx context.Context, actor hosts.User, hostID, local, name string) (string, error) {
	resolver := p.server.services.Hosts
	if resolver == nil {
		return "", errors.New("主机服务不可用")
	}
	host, err := resolver.AuthorizeHost(actor, hostID)
	if err != nil {
		return "", err
	}
	if strings.EqualFold(host.ConnectionMode, "agent") {
		remote := "/opt/server-panel/apps/.server-panel-software-artifacts/" + path.Base(name)
		if err := p.files.UploadFile(ctx, actor, hostID, remote, local); err != nil {
			return "", fmt.Errorf("无法把备份传到演练虚拟机：%w", err)
		}
		return remote, nil
	}
	connections := p.server.services.HostConnections
	if connections == nil || p.server.services.HostKey == nil {
		return "", errors.New("SSH 连接不可用")
	}
	connection, err := connections.ConnectDirect(ctx, actor, hostID, p.server.services.HostKey)
	if err != nil {
		return "", err
	}
	defer connection.Close()
	client, err := connection.OpenSFTP()
	if err != nil {
		return "", err
	}
	defer client.Close()
	home, err := client.Getwd()
	if err != nil || home == "" {
		home = "/home/drill"
	}
	remote := path.Join(home, path.Base(name))
	source, err := os.Open(local)
	if err != nil {
		return "", err
	}
	defer source.Close()
	target, err := client.Create(remote)
	if err != nil {
		return "", fmt.Errorf("无法把备份传到演练虚拟机：%w", err)
	}
	stop := context.AfterFunc(ctx, func() { _ = target.Close() })
	defer stop()
	if _, err := io.Copy(target, source); err != nil {
		_ = target.Close()
		return "", fmt.Errorf("无法把备份传到演练虚拟机：%w", err)
	}
	if err := target.Close(); err != nil {
		return "", err
	}
	return remote, nil
}

func (p *drillPanel) Family(ctx context.Context, actor hosts.User, hostID string) string {
	exec := p.server.services.HostExec
	if exec == nil || hostID == "" {
		return ""
	}
	result, err := exec.RunRoot(ctx, actor, hostID, backupcenter.HostFactsScript, 30*time.Second)
	if err != nil {
		return ""
	}
	return backupcenter.ParseHostFacts(result.Output).Family
}

// Sites reads the source host's websites (domain, folder, PHP or not).
func (p *drillPanel) Sites(ctx context.Context, actor hosts.User, hostID string) []restoredrill.Site {
	out := []restoredrill.Site{}
	operations := p.server.services.Operations
	if operations == nil || hostID == "" {
		return out
	}
	short, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	result, err := operations.Run(short, actor, hostID, protocol.OperationRequest{Area: "website", Action: "list"})
	if err != nil {
		return out
	}
	return parseDrillSites(result.Output)
}

// parseDrillSites reads the website list: site, domain, enabled, port,
// root, proxy, name, k8s, kind, … separated by tabs.
func parseDrillSites(output string) []restoredrill.Site {
	out := []restoredrill.Site{}
	for _, line := range strings.Split(strings.ReplaceAll(output, "\r", ""), "\n") {
		fields := strings.Split(line, "\t")
		if len(fields) < 5 || fields[0] != "site" || fields[1] == "" || fields[4] == "" || fields[4] == "-" {
			continue
		}
		if len(fields) > 5 && fields[5] != "" && fields[5] != "-" {
			continue // a reverse proxy has nothing on disk to restore
		}
		php := len(fields) > 8 && strings.EqualFold(fields[8], "php")
		out = append(out, restoredrill.Site{Domain: strings.ToLower(fields[1]), Root: fields[4], PHP: php})
	}
	return out
}

// Deny lists the addresses of the panel's hosts, drill machines aside.
func (p *drillPanel) Deny(context.Context) []string {
	resolver := p.server.services.Hosts
	if resolver == nil {
		return nil
	}
	items, err := resolver.AccessibleHosts(hosts.User{ID: "restore-drill", Role: "admin"})
	if err != nil {
		return nil
	}
	seen := map[string]bool{}
	out := []string{}
	for _, host := range items {
		if drillHosts.has(host.ID) {
			continue
		}
		address := strings.TrimSpace(host.Address)
		if ip := net.ParseIP(address); ip != nil && ip.To4() != nil && !seen[ip.String()] {
			seen[ip.String()] = true
			out = append(out, ip.String())
		}
	}
	sort.Strings(out)
	return out
}

// ---- task center and duty feed ----

func drillTask(drill backupcenter.Drill) taskcenter.Task {
	status := taskcenter.Running
	failure := ""
	switch drill.Status {
	case backupcenter.DrillPassed:
		status = taskcenter.Success
	case backupcenter.DrillCancelled:
		status = taskcenter.Cancelled
	case backupcenter.DrillFailed:
		status = taskcenter.Failed
		for _, step := range drill.Steps {
			if !step.OK && !step.Pending {
				failure = step.Name + "：" + step.Detail
				break
			}
		}
	}
	message := ""
	for _, step := range drill.Steps {
		message = step.Name
	}
	if drill.Cleanup == "failed" {
		message = "清理失败：" + drill.CleanupDetail
	}
	progress := min(len(drill.Steps)*100/9, 95)
	if drill.Finished() {
		progress = 100
	}
	name := "还原到虚拟机验证"
	if drill.Artifact != "" {
		name += " · " + drill.Artifact
	}
	return taskcenter.Task{ID: drill.ID, UserID: drill.UserID, Source: taskcenter.SourceDrill, SourceID: drill.ID, Name: name, Status: status, Progress: progress, Message: message, ErrorMessage: failure}
}

type drillTaskAdapter struct {
	runner *restoredrill.Runner
	center *backupcenter.Service
}

func (a drillTaskAdapter) Cancel(ctx context.Context, task taskcenter.Task) (taskcenter.Task, error) {
	if err := a.runner.Cancel(ctx, hosts.User{ID: task.UserID, Role: "admin"}, task.SourceID); err != nil {
		return taskcenter.Task{}, taskcenter.ErrNotCancellable
	}
	task.Message = "正在取消，演练虚拟机会被删除"
	return task, nil
}

// Retry runs the policy's drill again.
func (a drillTaskAdapter) Retry(ctx context.Context, actor hosts.User, previous, _ taskcenter.Task) (taskcenter.Task, error) {
	old, err := a.center.DrillReport(ctx, previous.SourceID)
	if err != nil {
		return taskcenter.Task{}, err
	}
	drill, err := a.runner.Start(ctx, actor, old.PolicyID, "manual")
	if err != nil {
		return taskcenter.Task{}, err
	}
	return drillTask(drill), nil
}

func (a drillTaskAdapter) RecoverInterrupted(ctx context.Context, _ hosts.User, item taskcenter.Task) (taskcenter.Task, error) {
	drill, err := a.center.DrillReport(ctx, item.SourceID)
	if err != nil || drill.Status == backupcenter.DrillRunning {
		return taskcenter.Task{ID: item.ID, UserID: item.UserID, Source: item.Source, SourceID: item.SourceID, Name: item.Name, Status: taskcenter.Interrupted, Progress: -1, Message: "面板重启，演练中断；虚拟机会被删除"}, nil
	}
	return drillTask(drill), nil
}

// drillItems: failed drills and failed clean-ups wait for a person (7
// days), passed drills are handled (24 hours), and a policy skipped three
// times in a row is raised once.
func drillItems(ctx context.Context, center *backupcenter.Service, now time.Time) ([]duty.Item, error) {
	drills, err := center.RecentDrills(ctx, "", 300)
	if err != nil {
		return nil, err
	}
	names := map[string]string{}
	if policies, err := center.ListPolicies(ctx); err == nil {
		for _, policy := range policies {
			names[policy.ID] = policy.Name
		}
	}
	out := []duty.Item{}
	byPolicy := map[string][]backupcenter.Drill{}
	for _, drill := range drills {
		if drill.Mode != backupcenter.DrillModeVM {
			continue
		}
		byPolicy[drill.PolicyID] = append(byPolicy[drill.PolicyID], drill)
		age := now.Sub(drill.At)
		name := nonEmptyText(names[drill.PolicyID], drill.PolicyID)
		ref := duty.Ref{Type: "task", ID: drill.ID, Path: "/backups?drills=" + url.QueryEscape(drill.PolicyID)}
		params := map[string]string{"name": name}
		if drill.Cleanup == "failed" && age <= 7*24*time.Hour {
			item := duty.New(duty.GroupDecide, duty.KindDrillCleanup, "drill-cleanup:"+drill.ID, params)
			item.Level, item.Ref, item.At, item.Actor = "warning", ref, drill.At, drill.UserID
			out = append(out, item)
		}
		switch {
		case drill.Status == backupcenter.DrillFailed && age <= 7*24*time.Hour:
			item := duty.New(duty.GroupDecide, duty.KindDrillFailed, "drill:"+drill.ID, params)
			item.Level, item.Ref, item.At, item.Actor = "warning", ref, drill.At, drill.UserID
			out = append(out, item)
		case drill.Status == backupcenter.DrillPassed && age <= 24*time.Hour:
			item := duty.New(duty.GroupHandled, duty.KindDrillPassed, "drill:"+drill.ID, params)
			item.Ref, item.At, item.Actor = ref, drill.At, drill.UserID
			out = append(out, item)
		}
	}
	for policyID, list := range byPolicy {
		if restoredrill.SkipStreak(list) >= 3 {
			name := nonEmptyText(names[policyID], policyID)
			item := duty.New(duty.GroupDecide, duty.KindDrillSkipped, "drill-skip:"+policyID+":"+list[0].ID, map[string]string{"name": name})
			item.Ref, item.At = duty.Ref{Type: "policy", ID: policyID, Path: "/backups?drills=" + url.QueryEscape(policyID)}, list[0].At
			out = append(out, item)
		}
	}
	return out, nil
}
