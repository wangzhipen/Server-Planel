//go:build windows

package main

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// Scenarios build a set of machines that work together, from nothing to
// ready, in one job: a three-server K3s cluster with high availability,
// a LNMP web server, MySQL with a replica, Redis with Sentinel. Every
// machine joins the panel through its Agent; the panel then sees them as
// ordinary hosts (the cluster in Kubernetes, the site in Websites).
//
// Passwords the scenario makes are written to labScenarioSecrets inside
// the machines (root only) and are not kept on this computer.

const (
	labScenarioImage   = "ubuntu-24.04-minimal"
	labScenarioSecrets = "/root/lab-scenario.txt"
	labScenarioUser    = "lab"
)

type labScenarioDef struct {
	ID        string `json:"id"`
	NameZh    string `json:"nameZh"`
	NameEn    string `json:"nameEn"`
	SummaryZh string `json:"summaryZh"`
	SummaryEn string `json:"summaryEn"`
	Machines  int    `json:"machines"`
	CPUs      int    `json:"cpus"`
	MemoryMB  int    `json:"memoryMb"`
	DiskGB    int    `json:"diskGb"`
	MinMemory int    `json:"minMemoryMb"`
	Prefix    string `json:"prefix"`
	Minutes   int    `json:"minutes"` // about how long it takes with WHPX
}

var labScenarios = []labScenarioDef{
	{ID: "k8s-ha", NameZh: "K8s 三节点高可用", NameEn: "Kubernetes, 3 servers (HA)", Prefix: "k8s",
		SummaryZh: "三台虚拟机组成 K3s 高可用集群：内嵌 etcd、kube-vip 虚拟 IP，任意一台停机 API 仍可用；完成后出现在面板「Kubernetes」里。",
		SummaryEn: "Three machines as a highly available K3s cluster: embedded etcd and a kube-vip virtual IP keep the API up while any one is down; it appears under Kubernetes in the panel.",
		Machines:  3, CPUs: 2, MemoryMB: 2048, DiskGB: 20, MinMemory: 2048, Minutes: 25},
	{ID: "lnmp", NameZh: "LNMP 网站", NameEn: "LNMP web server", Prefix: "web",
		SummaryZh: "一台虚拟机装好 Nginx、PHP-FPM、MariaDB，并建好一个 PHP 站点和数据库；站点直接出现在面板「网站」里。",
		SummaryEn: "One machine with Nginx, PHP-FPM and MariaDB, a PHP site and its database; the site appears under Websites in the panel.",
		Machines:  1, CPUs: 2, MemoryMB: 2048, DiskGB: 12, MinMemory: 1024, Minutes: 8},
	{ID: "mysql-replica", NameZh: "MySQL 主从复制", NameEn: "MySQL with a replica", Prefix: "mysql",
		SummaryZh: "两台虚拟机：MySQL 8 主库和从库，基于 GTID 自动定位复制，从库只读。",
		SummaryEn: "Two machines: a MySQL 8 source and a read-only replica, replicating with GTID auto-positioning.",
		Machines:  2, CPUs: 2, MemoryMB: 2048, DiskGB: 12, MinMemory: 1024, Minutes: 10},
	{ID: "redis-sentinel", NameZh: "Redis 哨兵", NameEn: "Redis with Sentinel", Prefix: "redis",
		SummaryZh: "三台虚拟机：一主两从的 Redis，加三个 Sentinel（法定人数 2），主库停机后自动切换。",
		SummaryEn: "Three machines: Redis with one primary and two replicas, and three Sentinels (quorum 2) that fail over when the primary is down.",
		Machines:  3, CPUs: 1, MemoryMB: 1024, DiskGB: 10, MinMemory: 768, Minutes: 8},
}

func labScenarioByID(id string) (labScenarioDef, bool) {
	for _, scenario := range labScenarios {
		if scenario.ID == id {
			return scenario, true
		}
	}
	return labScenarioDef{}, false
}

// labScenarioRun is one scenario built (or being built) here.
type labScenarioRun struct {
	ID        string   `json:"id"`
	Scenario  string   `json:"scenario"`
	Prefix    string   `json:"prefix"`
	Machines  []string `json:"machines"`  // machine IDs, in order
	Names     []string `json:"names"`     // machine names, in order
	Addresses []string `json:"addresses"` // their lab network addresses
	VIP       string   `json:"vip,omitempty"`
	ClusterID string   `json:"clusterId,omitempty"`
	Domain    string   `json:"domain,omitempty"`
	Forward   int      `json:"forward,omitempty"`
	PanelName string   `json:"panelName,omitempty"`
	// KnownHosts are the panel hosts that existed before the machines joined:
	// an old host with a machine's name is never taken for it. HostIDs are
	// the machines' hosts once found, in order.
	KnownHosts []string  `json:"knownHosts,omitempty"`
	HostIDs    []string  `json:"hostIds,omitempty"`
	State      string    `json:"state"` // running, done, failed
	Step       string    `json:"step,omitempty"`
	Error      string    `json:"error,omitempty"`
	JobID      string    `json:"jobId,omitempty"`
	CreatedAt  time.Time `json:"createdAt"`
	Finished   time.Time `json:"finished,omitempty"`
}

type labScenarioRequest struct {
	Scenario string `json:"scenario"`
	Prefix   string `json:"prefix"`
	CPUs     int    `json:"cpus"`
	MemoryMB int    `json:"memoryMb"`
	DiskGB   int    `json:"diskGb"`
	Domain   string `json:"domain,omitempty"`  // lnmp
	Forward  int    `json:"forward,omitempty"` // lnmp: a port on this computer to the site
	Group    string `json:"group,omitempty"`
}

var (
	labPrefixPattern = regexp.MustCompile(`^[a-z][a-z0-9-]{0,20}[a-z0-9]$`)
	labDomainPattern = regexp.MustCompile(`^([a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?\.)+[a-z][a-z0-9-]{0,61}[a-z0-9]$`)
)

func (l *Lab) scenarioRuns() []labScenarioRun {
	l.mu.Lock()
	defer l.mu.Unlock()
	runs := make([]labScenarioRun, len(l.settings.Scenarios))
	copy(runs, l.settings.Scenarios)
	return runs
}

func (l *Lab) updateRun(id string, change func(run *labScenarioRun)) {
	l.mu.Lock()
	for index := range l.settings.Scenarios {
		if l.settings.Scenarios[index].ID == id {
			change(&l.settings.Scenarios[index])
		}
	}
	l.mu.Unlock()
	_ = l.saveSettings()
}

// reservedLabIPs are lab addresses that scenarios hold for machines being
// made and for virtual IPs; no new machine gets one of them.
func (l *Lab) reservedLabIPs() map[string]bool {
	reserved := map[string]bool{}
	for _, run := range l.scenarioRuns() {
		if run.VIP != "" {
			reserved[run.VIP] = true
		}
		if run.State == "running" {
			for _, address := range run.Addresses {
				reserved[address] = true
			}
		}
	}
	return reserved
}

// freeLabIPs are the n lowest addresses no machine has and nothing holds.
func (l *Lab) freeLabIPs(n int, from int) ([]string, error) {
	taken := l.reservedLabIPs()
	for _, vm := range l.machines() {
		taken[vm.LabIP] = true
	}
	var found []string
	for host := max(from, labNetFirst); host <= labNetLast && len(found) < n; host++ {
		if address := labNetPrefix + strconv.Itoa(host); !taken[address] {
			found = append(found, address)
		}
	}
	if len(found) < n {
		return nil, errors.New("the lab network is full")
	}
	return found, nil
}

func labSecret() string {
	data := make([]byte, 12)
	_, _ = rand.Read(data)
	return hex.EncodeToString(data)
}

func labSlug(domain string) string { return strings.ReplaceAll(domain, ".", "-") }

func (l *Lab) validateScenario(request *labScenarioRequest, scenario labScenarioDef, engine labEngine) error {
	request.Prefix = strings.TrimSpace(request.Prefix)
	request.Domain = strings.ToLower(strings.TrimSpace(request.Domain))
	if request.CPUs == 0 {
		request.CPUs = scenario.CPUs
	}
	if request.MemoryMB == 0 {
		request.MemoryMB = scenario.MemoryMB
	}
	if request.DiskGB == 0 {
		request.DiskGB = scenario.DiskGB
	}
	switch {
	case !labPrefixPattern.MatchString(request.Prefix):
		return errors.New("the name prefix must start with a letter and use 2 to 22 lowercase letters, digits or -")
	case request.CPUs < 1 || request.CPUs > engine.CPUs:
		return fmt.Errorf("CPUs must be between 1 and %d (this computer's logical processors)", engine.CPUs)
	case request.MemoryMB < scenario.MinMemory:
		return fmt.Errorf("this scenario needs at least %d MB of memory per machine", scenario.MinMemory)
	case engine.MemoryMB > 0 && int64(request.MemoryMB*scenario.Machines) > engine.MemoryMB-1024:
		return fmt.Errorf("%d machines with %d MB each do not fit in this computer's memory (at most %d MB in all, leaving 1 GB to Windows)", scenario.Machines, request.MemoryMB, engine.MemoryMB-1024)
	case request.DiskGB < 8 || request.DiskGB > 2048:
		return errors.New("the disk must be 8 to 2048 GB")
	case utf8Len(request.Group) > 40 || strings.ContainsAny(request.Group, "\r\n\t"):
		return errors.New("a group name is at most 40 characters on one line")
	}
	if scenario.ID == "lnmp" {
		if request.Domain == "" {
			request.Domain = request.Prefix + ".lab"
		}
		if len(request.Domain) > 100 || !labDomainPattern.MatchString(request.Domain) {
			return errors.New("the site's domain must look like site.example or blog.lab")
		}
		if request.Forward != 0 {
			if err := l.checkForward(labVM{}, labForward{Proto: "tcp", HostPort: request.Forward, GuestPort: 80}); err != nil {
				return err
			}
		}
	} else {
		request.Domain, request.Forward = "", 0
	}
	names := map[string]bool{}
	for index := 1; index <= scenario.Machines; index++ {
		names[request.Prefix+"-"+strconv.Itoa(index)] = true
	}
	for _, vm := range l.machines() {
		if names[vm.Name] {
			return fmt.Errorf("a machine named %s already exists; choose another prefix", vm.Name)
		}
	}
	for _, run := range l.scenarioRuns() {
		if run.State == "running" && run.Prefix == request.Prefix {
			return errors.New("a scenario with this prefix is being built")
		}
	}
	return nil
}

func utf8Len(text string) int { return len([]rune(text)) }

type labPanelHost struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

func panelHosts(ctx context.Context, gateway *Gateway) ([]labPanelHost, error) {
	var answer struct {
		Hosts []labPanelHost `json:"hosts"`
	}
	err := panelCall(ctx, gateway, http.MethodGet, "/api/v8/hosts", nil, &answer)
	return answer.Hosts, err
}

// startScenario checks the request and the panel, then builds the scenario
// in one job.
func (l *Lab) startScenario(request labScenarioRequest, gateway *Gateway) (*labJob, error) {
	scenario, ok := labScenarioByID(request.Scenario)
	if !ok {
		return nil, errors.New("choose a scenario from the list")
	}
	engine := l.refreshEngine(false)
	if !engine.Found {
		return nil, errors.New("install QEMU first")
	}
	if err := l.validateScenario(&request, scenario, engine); err != nil {
		return nil, err
	}
	image, ok := labImageByID(labScenarioImage)
	if !ok {
		return nil, errors.New("the scenario image is missing from the list")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	hosts, err := panelHosts(ctx, gateway)
	cancel()
	if err != nil {
		return nil, err
	}
	for _, host := range hosts {
		if strings.HasPrefix(host.Name, request.Prefix+"-") {
			if _, err := strconv.Atoi(strings.TrimPrefix(host.Name, request.Prefix+"-")); err == nil {
				return nil, fmt.Errorf("the panel already has a host named %s; choose another prefix", host.Name)
			}
		}
	}
	addresses, err := l.freeLabIPs(scenario.Machines, labNetFirst)
	if err != nil {
		return nil, err
	}
	run := labScenarioRun{ID: shortID(), Scenario: scenario.ID, Prefix: request.Prefix, Addresses: addresses, Domain: request.Domain, Forward: request.Forward, PanelName: gateway.panel.Name, State: "running", CreatedAt: time.Now()}
	for index := 1; index <= scenario.Machines; index++ {
		run.Names = append(run.Names, request.Prefix+"-"+strconv.Itoa(index))
	}
	if scenario.ID == "k8s-ha" {
		// The virtual IP sits apart from the machines' addresses.
		vip, err := l.freeLabIPs(1, 100)
		if err != nil {
			return nil, err
		}
		run.VIP = vip[0]
	}
	l.mu.Lock()
	l.settings.Scenarios = append(l.settings.Scenarios, run)
	l.mu.Unlock()
	_ = l.saveSettings()
	job, err := l.startJob("scenario", "scenario:"+run.ID, "Preparing "+scenario.NameEn, func(ctx context.Context, job *labJob) error {
		err := l.buildScenario(ctx, job, scenario, image, request, &run, gateway)
		if err == nil {
			l.report(job, 1, scenario.NameEn+" "+run.Prefix+" is ready")
		}
		l.updateRun(run.ID, func(saved *labScenarioRun) {
			saved.Machines, saved.ClusterID, saved.Finished = run.Machines, run.ClusterID, time.Now()
			if err != nil {
				saved.State, saved.Error = "failed", err.Error()
			} else {
				saved.State, saved.Step = "done", ""
			}
		})
		return err
	})
	if err != nil {
		l.mu.Lock()
		kept := l.settings.Scenarios[:0]
		for _, other := range l.settings.Scenarios {
			if other.ID != run.ID {
				kept = append(kept, other)
			}
		}
		l.settings.Scenarios = kept
		l.mu.Unlock()
		_ = l.saveSettings()
		return nil, err
	}
	l.updateRun(run.ID, func(saved *labScenarioRun) { saved.JobID = job.ID })
	return job, nil
}

func (l *Lab) buildScenario(ctx context.Context, job *labJob, scenario labScenarioDef, image labImage, request labScenarioRequest, run *labScenarioRun, gateway *Gateway) error {
	step := func(progress float64, message string) {
		l.report(job, progress, message)
		l.updateRun(run.ID, func(saved *labScenarioRun) { saved.Step = message })
	}
	step(0.01, "Getting "+image.Name+" ready")
	if err := l.ensureImage(ctx, image, job, 0.01, 0.1); err != nil {
		return err
	}
	known, err := panelHosts(ctx, gateway)
	if err != nil {
		return err
	}
	for _, host := range known {
		run.KnownHosts = append(run.KnownHosts, host.ID)
	}
	l.updateRun(run.ID, func(saved *labScenarioRun) { saved.KnownHosts = run.KnownHosts })
	secret := labSecret()
	var jobs []*labJob
	for index, name := range run.Names {
		step(0.1+0.02*float64(index), "Creating "+name)
		var enrollment struct {
			Command string `json:"linuxInstallCommand"`
		}
		if err := panelCall(ctx, gateway, http.MethodPost, "/api/v8/agent/enrollment-token", map[string]any{"ttlMinutes": 240}, &enrollment); err != nil {
			return err
		}
		if enrollment.Command == "" {
			return errors.New("the panel did not issue an Agent install command")
		}
		create := labCreateRequest{
			Name: name, ImageID: image.ID, CPUs: request.CPUs, MemoryMB: request.MemoryMB, DiskGB: request.DiskGB, Username: labScenarioUser,
			AgentCommand: enrollment.Command, Start: true, Autostart: false, LabNetwork: true, Group: request.Group,
			Script: scenarioScript(scenario.ID, index, *run, secret), labIP: run.Addresses[index],
		}
		if create.Group == "" {
			create.Group = request.Prefix
		}
		created, vm, err := l.create(create, gateway.panel)
		if err != nil {
			return fmt.Errorf("%s: %w", name, err)
		}
		l.mu.Lock()
		created.quiet = true
		l.mu.Unlock()
		run.Machines = append(run.Machines, vm.ID)
		l.updateRun(run.ID, func(saved *labScenarioRun) { saved.Machines = run.Machines })
		jobs = append(jobs, created)
	}
	// The machines boot, join the panel and run their scripts side by side.
	step(0.18, "Starting "+strings.Join(run.Names, ", "))
	for {
		done, total := 0, 0.0
		for _, created := range jobs {
			current, ok := l.jobByID(created.ID)
			if !ok {
				return errors.New("a machine's job was lost")
			}
			if current.State == "failed" {
				return fmt.Errorf("%s: %s", current.Target, current.Error)
			}
			if current.State == "done" {
				done++
			}
			total += current.Progress
		}
		l.report(job, 0.18+0.42*total/float64(len(jobs)), fmt.Sprintf("Machines ready: %d of %d", done, len(jobs)))
		if done == len(jobs) {
			break
		}
		if err := labSleep(ctx, 5*time.Second); err != nil {
			return err
		}
	}
	return l.finishScenario(ctx, step, scenario, run, gateway)
}

// finishScenario does the scenario's work in the panel once its machines
// are ready; a retry starts here.
func (l *Lab) finishScenario(ctx context.Context, step func(float64, string), scenario labScenarioDef, run *labScenarioRun, gateway *Gateway) error {
	step(0.6, "Finding the machines in the panel")
	hostIDs := run.HostIDs
	if len(hostIDs) != len(run.Names) {
		found, err := l.scenarioHosts(ctx, gateway, run.Names, run.KnownHosts)
		if err != nil {
			return err
		}
		hostIDs = found
		run.HostIDs = found
		l.updateRun(run.ID, func(saved *labScenarioRun) { saved.HostIDs = found })
	}
	switch scenario.ID {
	case "k8s-ha":
		return l.buildK8sHA(ctx, step, gateway, run, hostIDs)
	case "lnmp":
		if run.Forward != 0 && !l.hasForward(run.Machines[0], run.Forward) {
			step(0.8, "Forwarding port "+strconv.Itoa(run.Forward)+" to the site")
			if err := l.addForward(run.Machines[0], labForward{Proto: "tcp", HostPort: run.Forward, GuestPort: 80, Note: run.Domain}); err != nil {
				return fmt.Errorf("the site is ready, but the port forward failed: %w", err)
			}
		}
		step(0.9, "Checking the site in the panel's Websites")
		return l.panelHasSite(ctx, gateway, hostIDs[0], run.Domain)
	case "mysql-replica":
		step(0.9, "Checking replication")
		return l.checkOnMachine(ctx, run.Machines[1], `sudo mysql -e 'SHOW REPLICA STATUS\G' | grep -E 'Replica_(IO|SQL)_Running: Yes' | wc -l`, "2", "the replica is not replicating")
	case "redis-sentinel":
		step(0.9, "Checking the Sentinels")
		return l.checkOnMachine(ctx, run.Machines[0], `redis-cli -p 26379 sentinel ckquorum lab 2>&1 | cut -c1-2`, "OK", "the Sentinels do not agree on the primary")
	}
	return nil
}

func labSleep(ctx context.Context, wait time.Duration) error {
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-time.After(wait):
		return nil
	}
}

func (l *Lab) jobByID(id string) (labJob, bool) {
	for _, job := range l.jobList() {
		if job.ID == id {
			return job, true
		}
	}
	return labJob{}, false
}

// scenarioHosts finds the machines among the panel's hosts by name, leaving
// out the hosts in known (there before the machines joined).
func (l *Lab) scenarioHosts(ctx context.Context, gateway *Gateway, names, known []string) ([]string, error) {
	old := map[string]bool{}
	for _, id := range known {
		old[id] = true
	}
	deadline := time.Now().Add(5 * time.Minute)
	for {
		hosts, err := panelHosts(ctx, gateway)
		if err == nil {
			ids := make([]string, len(names))
			found := 0
			for index, name := range names {
				for _, host := range hosts {
					if host.Name == name && !old[host.ID] {
						ids[index] = host.ID
					}
				}
				if ids[index] != "" {
					found++
				}
			}
			if found == len(names) {
				return ids, nil
			}
		}
		if time.Now().After(deadline) {
			if err != nil {
				return nil, err
			}
			return nil, errors.New("the machines' Agents did not appear in the panel's hosts within 5 minutes")
		}
		if err := labSleep(ctx, 5*time.Second); err != nil {
			return nil, err
		}
	}
}

func (l *Lab) checkOnMachine(ctx context.Context, id, command, want, problem string) error {
	vm, err := l.machine(id)
	if err != nil {
		return err
	}
	deadline := time.Now().Add(3 * time.Minute)
	for {
		output, err := l.runSSH(ctx, vm, command, time.Minute)
		if err == nil && strings.TrimSpace(output) == want {
			return nil
		}
		if time.Now().After(deadline) {
			return fmt.Errorf("%s on %s: %s", problem, vm.Name, clip(output, 300))
		}
		if err := labSleep(ctx, 5*time.Second); err != nil {
			return err
		}
	}
}

func (l *Lab) panelHasSite(ctx context.Context, gateway *Gateway, hostID, domain string) error {
	deadline := time.Now().Add(3 * time.Minute)
	for {
		var answer struct {
			Result map[string]any `json:"result"`
		}
		err := panelCall(ctx, gateway, http.MethodPost, "/api/v8/hosts/"+url.PathEscape(hostID)+"/operations/website", map[string]any{"area": "website", "action": "list"}, &answer)
		if err == nil && strings.Contains(fmt.Sprint(answer.Result), domain) {
			return nil
		}
		if time.Now().After(deadline) {
			if err != nil {
				return fmt.Errorf("the site is ready, but the panel's Websites could not be read: %w", err)
			}
			return fmt.Errorf("the site is ready, but the panel's Websites do not list %s", domain)
		}
		if err := labSleep(ctx, 5*time.Second); err != nil {
			return err
		}
	}
}

type panelTask struct {
	ID           string `json:"id"`
	Status       string `json:"status"`
	State        string `json:"state"`
	Error        string `json:"error"`
	Title        string `json:"title"`
	Kind         string `json:"kind"`
	ErrorMessage string `json:"errorMessage"`
}

func (l *Lab) buildK8sHA(ctx context.Context, step func(float64, string), gateway *Gateway, run *labScenarioRun, hostIDs []string) error {
	// A retry skips what is done: K3s running on the first machine, the
	// cluster in the panel, high availability on.
	if run.ClusterID == "" {
		first, err := l.machine(run.Machines[0])
		if err != nil {
			return err
		}
		if state, _ := l.runSSH(ctx, first, "systemctl is-active k3s", time.Minute); strings.TrimSpace(state) != "active" {
			if err := l.installK3s(ctx, step, gateway, run, hostIDs[0]); err != nil {
				return err
			}
		}
		step(0.72, "Adding the cluster to the panel")
		var cluster struct {
			Cluster struct {
				ID string `json:"id"`
			} `json:"cluster"`
		}
		if err := panelCall(ctx, gateway, http.MethodPost, "/api/v8/k8s/clusters", map[string]any{"mode": "agent", "name": run.Prefix, "hostId": hostIDs[0]}, &cluster); err != nil {
			return err
		}
		if cluster.Cluster.ID == "" {
			return errors.New("the panel did not add the cluster")
		}
		run.ClusterID = cluster.Cluster.ID
		l.updateRun(run.ID, func(saved *labScenarioRun) { saved.ClusterID = run.ClusterID })
	}
	return l.enableHA(ctx, step, gateway, run, hostIDs)
}

func (l *Lab) installK3s(ctx context.Context, step func(float64, string), gateway *Gateway, run *labScenarioRun, hostID string) error {
	step(0.62, "Installing K3s on "+run.Names[0])
	var catalog struct {
		Apps []struct {
			ID    string `json:"id"`
			Lines []struct {
				Versions []string `json:"versions"`
			} `json:"lines"`
		} `json:"apps"`
	}
	if err := panelCall(ctx, gateway, http.MethodGet, "/api/v8/market/catalog", nil, &catalog); err != nil {
		return err
	}
	version := ""
	for _, app := range catalog.Apps {
		if app.ID == "k3s" {
			for _, line := range app.Lines {
				if version == "" && len(line.Versions) > 0 {
					version = line.Versions[0]
				}
			}
		}
	}
	if version == "" {
		return errors.New("the panel's software market has no K3s version to install")
	}
	// The panel judges whether the host reaches the download sources from
	// what it found out earlier (kept 30 minutes); look again first, since
	// a machine that just joined may have been checked while still booting.
	_ = panelCall(ctx, gateway, http.MethodGet, "/api/v8/hosts/"+url.PathEscape(hostID)+"/market/check?refresh=1", nil, nil)
	var install struct {
		Task panelTask `json:"task"`
	}
	if err := panelCall(ctx, gateway, http.MethodPost, "/api/v8/hosts/"+url.PathEscape(hostID)+"/market/install", map[string]any{"appId": "k3s", "version": version, "confirm": true}, &install); err != nil {
		return err
	}
	if install.Task.ID == "" {
		return errors.New("the panel did not start the K3s install")
	}
	deadline := time.Now().Add(30 * time.Minute)
	for {
		var answer struct {
			Task panelTask `json:"task"`
		}
		if err := panelCall(ctx, gateway, http.MethodGet, "/api/v8/tasks/"+url.PathEscape(install.Task.ID), nil, &answer); err == nil {
			switch answer.Task.Status {
			case "success":
				return nil
			case "failed", "cancelled", "interrupted":
				if answer.Task.ErrorMessage != "" {
					return fmt.Errorf("installing K3s on %s %s: %s", run.Names[0], answer.Task.Status, clip(answer.Task.ErrorMessage, 400))
				}
				return fmt.Errorf("installing K3s on %s %s; its log is in the panel's task center", run.Names[0], answer.Task.Status)
			}
		}
		if time.Now().After(deadline) {
			return errors.New("installing K3s took more than 30 minutes")
		}
		if err := labSleep(ctx, 5*time.Second); err != nil {
			return err
		}
	}
}

func (l *Lab) enableHA(ctx context.Context, step func(float64, string), gateway *Gateway, run *labScenarioRun, hostIDs []string) error {
	base := "/api/v8/k8s/clusters/" + url.PathEscape(run.ClusterID)
	if l.haReady(ctx, gateway, base, len(hostIDs)) == nil {
		return nil
	}
	step(0.76, "Turning on high availability (virtual IP "+run.VIP+") and joining "+strings.Join(run.Names[1:], ", "))
	// A task left running by an earlier try is followed instead of starting
	// another one, and one that failed after high availability was turned on
	// (the cluster then refuses a second start) is resumed.
	waitFor, resume := "", ""
	var tasks struct {
		Tasks []panelTask `json:"tasks"`
	}
	if err := panelCall(ctx, gateway, http.MethodGet, base+"/tasks", nil, &tasks); err == nil {
		for _, task := range tasks.Tasks {
			switch {
			case task.State == "running":
				waitFor = task.ID
			case task.State == "failed" && task.Kind == "ha-enable":
				resume = task.ID
			}
		}
	}
	if waitFor == "" && resume != "" {
		if err := panelCall(ctx, gateway, http.MethodPost, base+"/tasks/"+url.PathEscape(resume)+"/resume", nil, nil); err != nil {
			return err
		}
		waitFor = resume
	}
	if waitFor == "" {
		var enable struct {
			Task panelTask `json:"task"`
		}
		if err := panelCall(ctx, gateway, http.MethodPost, base+"/ha", map[string]any{"vip": run.VIP, "servers": hostIDs[1:], "workers": []string{}}, &enable); err != nil {
			return err
		}
		waitFor = enable.Task.ID
	}
	deadline := time.Now().Add(45 * time.Minute)
	for done := false; !done; {
		var tasks struct {
			Tasks []panelTask `json:"tasks"`
		}
		if err := panelCall(ctx, gateway, http.MethodGet, base+"/tasks", nil, &tasks); err == nil {
			for _, task := range tasks.Tasks {
				if task.ID != waitFor {
					continue
				}
				switch task.State {
				case "succeeded":
					done = true
				case "failed", "rolledBack", "cancelled":
					return fmt.Errorf("turning on high availability %s: %s", task.State, clip(task.Error, 400))
				}
			}
		}
		if done {
			break
		}
		if time.Now().After(deadline) {
			return errors.New("turning on high availability took more than 45 minutes; see the cluster's tasks in the panel")
		}
		if err := labSleep(ctx, 10*time.Second); err != nil {
			return err
		}
	}
	step(0.95, "Checking the three servers")
	deadline = time.Now().Add(10 * time.Minute)
	for {
		err := l.haReady(ctx, gateway, base, len(hostIDs))
		if err == nil {
			return nil
		}
		if time.Now().After(deadline) {
			return err
		}
		if err := labSleep(ctx, 10*time.Second); err != nil {
			return err
		}
	}
}

// haReady says whether the cluster has high availability on, its virtual IP
// answering and every server running K3s.
func (l *Lab) haReady(ctx context.Context, gateway *Gateway, base string, servers int) error {
	var info struct {
		Info struct {
			HA      bool `json:"ha"`
			VIPUp   bool `json:"vipUp"`
			Servers []struct {
				Online bool   `json:"online"`
				K3s    string `json:"k3s"`
			} `json:"servers"`
		} `json:"info"`
	}
	if err := panelCall(ctx, gateway, http.MethodGet, base+"/ha", nil, &info); err != nil {
		return err
	}
	active := 0
	for _, server := range info.Info.Servers {
		if server.Online && server.K3s == "active" {
			active++
		}
	}
	switch {
	case !info.Info.HA:
		return errors.New("high availability is not on")
	case !info.Info.VIPUp:
		return errors.New("high availability is on, but the virtual IP does not answer")
	case active < servers:
		return fmt.Errorf("high availability is on, but only %d of %d servers are running K3s", active, servers)
	}
	return nil
}

// removeScenario forgets a scenario; with machines, its machines go to the
// recycle bin too. What it made in the panel stays there.
func (l *Lab) removeScenario(id string, machines bool) error {
	var run labScenarioRun
	found := false
	for _, candidate := range l.scenarioRuns() {
		if candidate.ID == id {
			run, found = candidate, true
		}
	}
	if !found {
		return errors.New("no such scenario")
	}
	if l.isBusy("scenario:" + id) {
		return errors.New("the scenario is still being built")
	}
	if machines {
		for _, machine := range run.Machines {
			if _, err := l.machine(machine); err != nil {
				continue
			}
			if err := l.remove(machine); err != nil {
				return err
			}
		}
	}
	l.mu.Lock()
	kept := l.settings.Scenarios[:0]
	for _, other := range l.settings.Scenarios {
		if other.ID != id {
			kept = append(kept, other)
		}
	}
	l.settings.Scenarios = kept
	l.mu.Unlock()
	return l.saveSettings()
}

// ---- scripts ----

const labScenarioPrelude = `set -eu
export DEBIAN_FRONTEND=noninteractive
apt_install() {
  n=0
  until apt-get -o DPkg::Lock::Timeout=600 update -q && apt-get -o DPkg::Lock::Timeout=600 install -y -q "$@"; do
    n=$((n+1)); [ "$n" -lt 4 ] || return 1; sleep 15
  done
}
umask 077
`

// scenarioScript is the first-boot script of the scenario's machine at index.
func scenarioScript(id string, index int, run labScenarioRun, secret string) string {
	me := run.Addresses[index]
	first := run.Addresses[0]
	secrets := func(lines ...string) string {
		return "cat > " + labScenarioSecrets + " <<'EOF'\n" + strings.Join(lines, "\n") + "\nEOF\nchmod 600 " + labScenarioSecrets + "\n"
	}
	switch id {
	case "lnmp":
		domain, slug := run.Domain, labSlug(run.Domain)
		return labScenarioPrelude + `echo "== LNMP: Nginx, PHP-FPM, MariaDB"
apt_install nginx php-fpm php-mysql mariadb-server curl
fpm=$(systemctl list-unit-files 'php*-fpm.service' --no-legend | awk '{print $1}' | head -n 1)
systemctl enable --now nginx mariadb "$fpm"
n=0; until ls /run/php/php*-fpm.sock >/dev/null 2>&1; do n=$((n+1)); [ "$n" -lt 30 ] || { echo "PHP-FPM did not start"; exit 1; }; sleep 2; done
sock=$(ls /run/php/php*-fpm.sock | head -n 1)
echo "== database lab"
mysql -e "CREATE DATABASE IF NOT EXISTS lab; CREATE USER IF NOT EXISTS 'lab'@'localhost' IDENTIFIED BY '` + secret + `'; GRANT ALL ON lab.* TO 'lab'@'localhost'; FLUSH PRIVILEGES;"
` + secrets("LNMP site "+domain, "MariaDB database: lab", "MariaDB user: lab", "MariaDB password: "+secret) + `echo "== site ` + domain + `"
umask 022
mkdir -p /var/www/` + domain + ` /etc/nginx/server-panel.d/` + slug + `
cat > /var/www/` + domain + `.db.php <<'EOF'
<?php return ['host' => 'localhost', 'name' => 'lab', 'user' => 'lab', 'password' => '` + secret + `'];
EOF
chown root:www-data /var/www/` + domain + `.db.php; chmod 640 /var/www/` + domain + `.db.php
cat > /var/www/` + domain + `/index.php <<'EOF'
<?php
$db = require __DIR__ . '/../` + domain + `.db.php';
try {
  $pdo = new PDO('mysql:host=' . $db['host'] . ';dbname=' . $db['name'], $db['user'], $db['password']);
  $version = $pdo->query('SELECT VERSION()')->fetchColumn();
  $status = 'connected to MariaDB ' . htmlspecialchars($version);
} catch (Exception $e) {
  $status = 'database error: ' . htmlspecialchars($e->getMessage());
}
?><!doctype html><meta charset="utf-8"><title>` + domain + `</title>
<h1>` + domain + `</h1><p>LNMP OK: PHP <?= PHP_VERSION ?>, <?= $status ?></p>
EOF
chown -R www-data:www-data /var/www/` + domain + `
rm -f /etc/nginx/sites-enabled/default
cat > /etc/nginx/conf.d/server-panel-` + slug + `.conf <<EOF
server {
    listen 80;
    server_name ` + domain + `;
    access_log /var/log/nginx/` + slug + `.access.log;
    error_log /var/log/nginx/` + slug + `.error.log;
    include /etc/nginx/server-panel.d/` + slug + `/*.conf;
    root /var/www/` + domain + `;
    index index.php index.html;
    location / { try_files \$uri \$uri/ /index.php?\$query_string; }
    location ~ \.php\$ { try_files \$uri =404; include fastcgi_params; fastcgi_param SCRIPT_FILENAME \$document_root\$fastcgi_script_name; fastcgi_pass unix:$sock; }
    location ~ /\.(?!well-known) { deny all; }
}
EOF
nginx -t
systemctl reload nginx
curl -fsS -H 'Host: ` + domain + `' http://127.0.0.1/ | grep -q 'LNMP OK: PHP' && curl -fsS -H 'Host: ` + domain + `' http://127.0.0.1/ | grep -q 'connected to MariaDB'
echo "== the site answers; credentials are in ` + labScenarioSecrets + `"
`
	case "mysql-replica":
		role := "source"
		extra := ""
		if index > 0 {
			role = "replica"
			extra = "read_only = ON\nrelay_log = relay-bin\n"
		}
		script := labScenarioPrelude + `echo "== MySQL 8 (` + role + `)"
apt_install mysql-server
cat > /etc/mysql/mysql.conf.d/90-server-panel-lab.cnf <<'EOF'
[mysqld]
bind-address = 0.0.0.0
server-id = ` + strconv.Itoa(index+1) + `
log_bin = mysql-bin
gtid_mode = ON
enforce_gtid_consistency = ON
report_host = ` + me + `
` + extra + `EOF
chmod 644 /etc/mysql/mysql.conf.d/90-server-panel-lab.cnf
systemctl restart mysql
mysql -e 'RESET MASTER' 2>/dev/null || mysql -e 'RESET BINARY LOGS AND GTIDS'
` + secrets("MySQL "+role+" "+me+" (source "+first+")", "Replication user: repl", "Replication password: "+secret, "Application user: lab (all databases, from 10.88.0.0/24)", "Application password: "+secret)
		if index == 0 {
			return script + `mysql -e "CREATE USER IF NOT EXISTS 'repl'@'10.88.0.%' IDENTIFIED BY '` + secret + `'; GRANT REPLICATION SLAVE ON *.* TO 'repl'@'10.88.0.%'; CREATE USER IF NOT EXISTS 'lab'@'10.88.0.%' IDENTIFIED BY '` + secret + `'; GRANT ALL ON *.* TO 'lab'@'10.88.0.%'; FLUSH PRIVILEGES;"
echo "== source ready"
`
		}
		return script + `echo "== waiting for the source at ` + first + `"
n=0; until mysql -h ` + first + ` -u repl -p'` + secret + `' --get-server-public-key -e 'SELECT 1' >/dev/null 2>&1; do n=$((n+1)); [ "$n" -lt 150 ] || { echo "the source did not answer"; exit 1; }; sleep 10; done
mysql -e "CHANGE REPLICATION SOURCE TO SOURCE_HOST='` + first + `', SOURCE_USER='repl', SOURCE_PASSWORD='` + secret + `', SOURCE_AUTO_POSITION=1, GET_SOURCE_PUBLIC_KEY=1; START REPLICA;"
n=0; until [ "$(mysql -e 'SHOW REPLICA STATUS\G' | grep -cE 'Replica_(IO|SQL)_Running: Yes')" = 2 ]; do n=$((n+1)); [ "$n" -lt 30 ] || { mysql -e 'SHOW REPLICA STATUS\G' | grep -E 'Running|Error'; exit 1; }; sleep 5; done
echo "== replicating from ` + first + `"
`
	case "redis-sentinel":
		replica := ""
		if index > 0 {
			replica = "replicaof " + first + " 6379\n"
		}
		return labScenarioPrelude + `echo "== Redis and Sentinel"
apt_install redis-server redis-sentinel
sed -i -e '/^bind /d' -e '/^protected-mode /d' -e '/^requirepass /d' -e '/^masterauth /d' -e '/^replicaof /d' -e '/^replica-announce-ip /d' /etc/redis/redis.conf
cat >> /etc/redis/redis.conf <<'EOF'
bind 0.0.0.0
protected-mode no
requirepass ` + secret + `
masterauth ` + secret + `
replica-announce-ip ` + me + `
` + replica + `EOF
systemctl restart redis-server
sed -i -e '/^sentinel /d' -e '/^bind /d' -e '/^protected-mode /d' /etc/redis/sentinel.conf
cat >> /etc/redis/sentinel.conf <<'EOF'
bind 0.0.0.0
protected-mode no
sentinel announce-ip ` + me + `
sentinel monitor lab ` + first + ` 6379 2
sentinel auth-pass lab ` + secret + `
sentinel down-after-milliseconds lab 5000
sentinel failover-timeout lab 60000
EOF
systemctl restart redis-sentinel
` + secrets("Redis "+me+" (primary "+first+", Sentinel master name: lab, port 26379)", "Redis password: "+secret) + `n=0; until redis-cli -a '` + secret + `' --no-auth-warning ping 2>/dev/null | grep -q PONG; do n=$((n+1)); [ "$n" -lt 30 ] || { echo "Redis did not start"; exit 1; }; sleep 2; done
echo "== Redis and Sentinel running"
`
	}
	return ""
}
