package k8s

import (
	"context"
	"encoding/json"
	"fmt"
	"net/netip"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/hosts"
)

// High availability for K3s clusters connected through the Agent.
//
// A cluster starts as one server (often on SQLite). Enabling HA restarts
// that server with embedded etcd (K3s moves the SQLite data over itself),
// and runs kube-vip on every control-plane node: one of them answers for a
// virtual IP on the nodes' network (ARP), so the API stays at one address
// while any single server is down. More servers join through the virtual
// IP; an odd number (3, 5) keeps etcd's quorum through one (two) failures.
//
// etcd is snapshotted on a schedule on every server (K3s' own snapshots) and
// on request; a restore resets the cluster to one snapshot on the first
// server and makes the others join it again.
//
// The panel reaches the cluster through the Agent of the first server and,
// while that host is away, of the next server that answers.

const (
	kubeVIPImage     = "ghcr.io/kube-vip/kube-vip:v0.8.9"
	haConfigFile     = "/etc/rancher/k3s/config.yaml.d/40-server-panel-ha.yaml"
	snapshotConfig   = "/etc/rancher/k3s/config.yaml.d/41-server-panel-etcd-snapshots.yaml"
	kubeVIPManifest  = "/var/lib/rancher/k3s/server/manifests/server-panel-kube-vip.yaml"
	defaultSnapCron  = "0 */6 * * *"
	defaultRetention = 12
)

var (
	interfaceName = regexp.MustCompile(`^[A-Za-z0-9_.:-]{1,15}$`)
	snapshotName  = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,200}$`)
	cronField     = regexp.MustCompile(`^[0-9*/,-]+$`)
)

// HAParams enable HA on a cluster.
type HAParams struct {
	VIP       string `json:"vip"`
	Interface string `json:"interface,omitempty"` // found from the VIP's route when empty
	// Servers (two or four more, for etcd's majority) and workers join
	// through the VIP once it answers, one after another.
	Servers []string `json:"servers,omitempty"`
	Workers []string `json:"workers,omitempty"`
}

type EtcdScheduleParams struct {
	Cron      string `json:"cron"`
	Retention int    `json:"retention"`
}

type EtcdRestoreParams struct {
	Snapshot string `json:"snapshot"`
}

type etcdSnapshotParams struct{}

// HAServer is one control-plane server as the panel sees it.
type HAServer struct {
	HostID  string `json:"hostId"`
	Node    string `json:"node"`
	Online  bool   `json:"online"` // its Agent answered
	K3s     string `json:"k3s"`    // active, inactive, …
	Leader  bool   `json:"leader"`
	Message string `json:"message,omitempty"`
}

type EtcdSnapshot struct {
	Name     string `json:"name"`
	Location string `json:"location"`
	Size     int64  `json:"size"`
	Created  string `json:"created"`
}

type HAInfo struct {
	HA        bool           `json:"ha"`
	VIP       string         `json:"vip"`
	VIPUp     bool           `json:"vipUp"`
	Datastore string         `json:"datastore"` // etcd or sqlite (or external)
	Servers   []HAServer     `json:"servers"`
	Nodes     []ClusterNode  `json:"nodes"`
	Snapshots []EtcdSnapshot `json:"snapshots"`
	Cron      string         `json:"cron"`
	Retention int            `json:"retention"`
}

func init() {
	runners["ha-enable"] = func(raw json.RawMessage) (taskRunner, error) {
		var params HAParams
		if err := json.Unmarshal(raw, &params); err != nil {
			return nil, err
		}
		return &haEnable{params: params}, nil
	}
	runners["etcd-snapshot"] = func(json.RawMessage) (taskRunner, error) { return &etcdSnapshotNow{}, nil }
	runners["etcd-schedule"] = func(raw json.RawMessage) (taskRunner, error) {
		var params EtcdScheduleParams
		if err := json.Unmarshal(raw, &params); err != nil {
			return nil, err
		}
		return &etcdSchedule{params: params}, nil
	}
	runners["etcd-restore"] = func(raw json.RawMessage) (taskRunner, error) {
		var params EtcdRestoreParams
		if err := json.Unmarshal(raw, &params); err != nil {
			return nil, err
		}
		return &etcdRestore{params: params}, nil
	}
}

// ---- scripts ----

// routeTo sets NIF and NIP to the interface and source address this host
// reaches peer by: the nodes' own network, not a NAT or container one.
func routeTo(peer string) string {
	return `R=$(ip -o route get ` + peer + ` 2>/dev/null | head -n1); NIF=$(echo "$R" | sed -n 's/.* dev \([^ ]*\).*/\1/p'); NIP=$(echo "$R" | sed -n 's/.* src \([0-9.]*\).*/\1/p')`
}

// registryMirrors is the K3s registry mirror file the panel writes (kept if
// the host has one).
var registryMirrors = []string{
	`mkdir -p /etc/rancher/k3s/config.yaml.d`,
	`[ -f /etc/rancher/k3s/registries.yaml ] || cat > /etc/rancher/k3s/registries.yaml <<'SPEOF'`,
	`mirrors:`,
	`  docker.io:`,
	`    endpoint: ["https://docker.m.daocloud.io", "https://dockerproxy.net"]`,
	`  ghcr.io:`,
	`    endpoint: ["https://ghcr.m.daocloud.io"]`,
	`  registry.k8s.io:`,
	`    endpoint: ["https://k8s.m.daocloud.io"]`,
	`  quay.io:`,
	`    endpoint: ["https://quay.m.daocloud.io"]`,
	`SPEOF`,
}

// firewalldEtcd opens what servers need between each other.
const firewalldEtcd = `if systemctl is-active -q firewalld 2>/dev/null; then firewall-cmd -q --permanent --add-port=2379-2380/tcp --add-port=6443/tcp --add-port=10250/tcp --add-port=8472/udp; firewall-cmd -q --reload; fi`

// haConfig is the drop-in a server runs with: the cluster's address (the
// VIP) in its certificate, its node address on the nodes' network, and,
// for a server joining, the server to join.
func haConfig(vip, join string, first bool) string {
	lines := []string{`cat > ` + haConfigFile + ` <<SPEOF`}
	if first {
		lines = append(lines, `cluster-init: true`)
	} else {
		lines = append(lines, `server: "https://`+join+`:6443"`)
	}
	lines = append(lines,
		`tls-san:`,
		`  - "`+vip+`"`,
		`node-ip: "$NIP"`,
		`flannel-iface: "$NIF"`,
		`SPEOF`,
		`[ -f `+snapshotConfig+` ] || printf 'etcd-snapshot-schedule-cron: "%s"\netcd-snapshot-retention: %s\n' '`+defaultSnapCron+`' `+strconv.Itoa(defaultRetention)+` > `+snapshotConfig,
	)
	return scriptLines(lines...)
}

// kubeVIP is the manifest K3s applies from its manifests folder: kube-vip
// on every control-plane node, announcing the VIP by ARP on iface.
func kubeVIP(vip, iface string) string {
	return `apiVersion: v1
kind: ServiceAccount
metadata:
  name: kube-vip
  namespace: kube-system
---
apiVersion: rbac.authorization.k8s.io/v1
kind: ClusterRole
metadata:
  name: system:kube-vip-role
rules:
  - apiGroups: [""]
    resources: ["services/status"]
    verbs: ["update"]
  - apiGroups: [""]
    resources: ["services", "endpoints"]
    verbs: ["list", "get", "watch", "update"]
  - apiGroups: [""]
    resources: ["nodes"]
    verbs: ["list", "get", "watch", "update", "patch"]
  - apiGroups: ["coordination.k8s.io"]
    resources: ["leases"]
    verbs: ["list", "get", "watch", "update", "create"]
  - apiGroups: ["discovery.k8s.io"]
    resources: ["endpointslices"]
    verbs: ["list", "get", "watch", "update"]
  - apiGroups: [""]
    resources: ["pods"]
    verbs: ["list"]
---
apiVersion: rbac.authorization.k8s.io/v1
kind: ClusterRoleBinding
metadata:
  name: system:kube-vip-binding
roleRef:
  apiGroup: rbac.authorization.k8s.io
  kind: ClusterRole
  name: system:kube-vip-role
subjects:
  - kind: ServiceAccount
    name: kube-vip
    namespace: kube-system
---
apiVersion: apps/v1
kind: DaemonSet
metadata:
  name: kube-vip
  namespace: kube-system
  labels:
    app.kubernetes.io/managed-by: server-panel
spec:
  selector:
    matchLabels:
      app.kubernetes.io/name: kube-vip
  template:
    metadata:
      labels:
        app.kubernetes.io/name: kube-vip
    spec:
      nodeSelector:
        node-role.kubernetes.io/control-plane: "true"
      hostNetwork: true
      serviceAccountName: kube-vip
      tolerations:
        - operator: Exists
          effect: NoSchedule
        - operator: Exists
          effect: NoExecute
      containers:
        - name: kube-vip
          image: ` + kubeVIPImage + `
          args: ["manager"]
          env:
            - {name: vip_arp, value: "true"}
            - {name: port, value: "6443"}
            - {name: vip_interface, value: "` + iface + `"}
            - {name: vip_cidr, value: "32"}
            - {name: cp_enable, value: "true"}
            - {name: cp_namespace, value: kube-system}
            - {name: vip_leaderelection, value: "true"}
            - {name: vip_leaseduration, value: "5"}
            - {name: vip_renewdeadline, value: "3"}
            - {name: vip_retryperiod, value: "1"}
            - {name: address, value: "` + vip + `"}
          securityContext:
            capabilities:
              add: ["NET_ADMIN", "NET_RAW"]
`
}

// HAEnableScript turns the single server into the first of an HA cluster.
// It prints @@NIF/@@NIP and ends with @@READY when K3s runs on etcd.
func HAEnableScript(vip, iface string) string {
	pickIface := `[ -n "$NIF" ] || { echo "@@ERROR route"; exit 3; }`
	if iface != "" {
		pickIface = `NIF='` + iface + `'; NIP=$(ip -o -4 addr show dev "$NIF" 2>/dev/null | awk '{split($4,a,"/"); print a[1]; exit}'); [ -n "$NIP" ] || { echo "@@ERROR iface"; exit 3; }`
	}
	return scriptLines(
		`unset HISTFILE`,
		`systemctl is-active -q k3s || { echo "@@ERROR notrunning"; exit 3; }`,
		routeTo(vip),
		pickIface,
		`echo "@@NIF $NIF"; echo "@@NIP $NIP"`,
		scriptLines(registryMirrors...),
		firewalldEtcd,
		haConfig(vip, "", true),
		`cat > `+kubeVIPManifest+` <<'SPEOF'`,
		kubeVIP(vip, "__IFACE__"),
		`SPEOF`,
		`sed -i "s/__IFACE__/$NIF/" `+kubeVIPManifest,
		`systemctl restart k3s || { journalctl -u k3s -n 20 --no-pager | cut -c1-240; echo "@@ERROR restart"; exit 4; }`,
		`for i in $(seq 1 60); do [ -d /var/lib/rancher/k3s/server/db/etcd ] && /usr/local/bin/k3s kubectl get --raw /readyz >/dev/null 2>&1 && { echo "@@READY"; break; }; sleep 5; done`,
	)
}

// HAJoinServerScript installs K3s as another server joining through join
// (the VIP), with the same version.
func HAJoinServerScript(vip, join, token, version string) string {
	versionEnv := ""
	if version != "" {
		versionEnv = "INSTALL_K3S_VERSION='" + version + "' "
	}
	return scriptLines(
		`unset HISTFILE`,
		`W=$(mktemp -d); trap 'rm -rf "$W"' EXIT`,
		routeTo(join),
		`[ -n "$NIP" ] || { echo "@@ERROR route"; exit 3; }`,
		`echo "@@NIF $NIF"; echo "@@NIP $NIP"`,
		scriptLines(registryMirrors...),
		firewalldK3s,
		firewalldEtcd,
		haConfig(vip, join, false),
		AuditEnableScript(),
		`curl -sfL -m 120 -o "$W/i.sh" https://rancher-mirror.rancher.cn/k3s/k3s-install.sh || curl -sfL -m 120 -o "$W/i.sh" https://get.k3s.io || { echo "@@ERROR download"; exit 4; }`,
		`export INSTALL_K3S_SKIP_SELINUX_RPM=true INSTALL_K3S_SELINUX_WARN=true`,
		k3sSources,
		versionEnv+`K3S_TOKEN='`+token+`' INSTALL_K3S_EXEC="server --write-kubeconfig-mode 600 $REG" sh "$W/i.sh" > "$W/log" 2>&1 || { tail -n 25 "$W/log"; echo "@@ERROR install"; exit 4; }`,
		`tail -n 4 "$W/log"`,
		`echo "@@STATE $(systemctl is-active k3s 2>/dev/null)"`,
	)
}

// HAAgentScript installs a worker joining through the VIP, with its node
// address on the nodes' network.
func HAAgentScript(join, token, version string) string {
	versionEnv := ""
	if version != "" {
		versionEnv = "INSTALL_K3S_VERSION='" + version + "' "
	}
	return scriptLines(
		`unset HISTFILE`,
		`W=$(mktemp -d); trap 'rm -rf "$W"' EXIT`,
		routeTo(join),
		scriptLines(registryMirrors...),
		firewalldK3s,
		`curl -sfL -m 120 -o "$W/i.sh" https://rancher-mirror.rancher.cn/k3s/k3s-install.sh || curl -sfL -m 120 -o "$W/i.sh" https://get.k3s.io || { echo "@@ERROR download"; exit 4; }`,
		`export INSTALL_K3S_SKIP_SELINUX_RPM=true INSTALL_K3S_SELINUX_WARN=true`,
		k3sSources,
		`FLAGS=""; [ -n "$NIP" ] && FLAGS="--node-ip $NIP --flannel-iface $NIF"`,
		versionEnv+`K3S_URL='https://`+join+`:6443' K3S_TOKEN='`+token+`' INSTALL_K3S_EXEC="agent $FLAGS" sh "$W/i.sh" > "$W/log" 2>&1 || { tail -n 25 "$W/log"; echo "@@ERROR install"; exit 4; }`,
		`tail -n 4 "$W/log"`,
		`echo "@@STATE $(systemctl is-active k3s-agent 2>/dev/null)"`,
	)
}

// haProbe reports a server's K3s state, whether its etcd member leads, and
// (on request) the snapshots and their schedule.
const haProbe = `echo "@@K3S $(systemctl is-active k3s 2>/dev/null)"
if [ -d /var/lib/rancher/k3s/server/db/etcd ]; then echo "@@DATASTORE etcd"; elif [ -f /var/lib/rancher/k3s/server/db/state.db ]; then echo "@@DATASTORE sqlite"; else echo "@@DATASTORE external"; fi
D=/var/lib/rancher/k3s/server/tls/etcd
L=$(curl -s -m 5 http://127.0.0.1:2381/metrics 2>/dev/null | awk '/^etcd_server_is_leader /{print $2}'); [ -n "$L" ] || [ ! -f $D/client.crt ] || L=$(curl -s -m 5 --cacert $D/server-ca.crt --cert $D/client.crt --key $D/client.key https://127.0.0.1:2379/metrics 2>/dev/null | awk '/^etcd_server_is_leader /{print $2}'); echo "@@LEADER $L"
echo "@@NODE $(hostname | tr 'A-Z' 'a-z')"`

const snapshotList = `/usr/local/bin/k3s etcd-snapshot ls 2>/dev/null | sed '1d; s/^/@@SNAP /'
for F in ` + snapshotConfig + `; do [ -f $F ] && sed 's/^/@@SNAPCFG /' $F; done; true`

func parseSnapshots(output string) []EtcdSnapshot {
	out := []EtcdSnapshot{}
	for _, line := range strings.Split(strings.ReplaceAll(output, "\r", ""), "\n") {
		fields := strings.Fields(line)
		if len(fields) < 5 || fields[0] != "@@SNAP" {
			continue
		}
		size, _ := strconv.ParseInt(fields[3], 10, 64)
		out = append(out, EtcdSnapshot{Name: fields[1], Location: fields[2], Size: size, Created: strings.Join(fields[4:], " ")})
	}
	return out
}

func parseSnapshotConfig(output string) (string, int) {
	cron, retention := "", 0
	for _, line := range strings.Split(strings.ReplaceAll(output, "\r", ""), "\n") {
		value, ok := strings.CutPrefix(strings.TrimSpace(line), "@@SNAPCFG ")
		if !ok {
			continue
		}
		key, setting, _ := strings.Cut(value, ":")
		setting = strings.Trim(strings.TrimSpace(setting), `"`)
		switch strings.TrimSpace(key) {
		case "etcd-snapshot-schedule-cron":
			cron = setting
		case "etcd-snapshot-retention":
			retention, _ = strconv.Atoi(setting)
		}
	}
	return cron, retention
}

// ---- service ----

func (s *Service) saveCluster(ctx context.Context, cluster Cluster) error {
	_, secret, err := s.Store.Get(ctx, cluster.ID)
	if err != nil {
		return err
	}
	cluster.UpdatedAt = s.now()
	if err := s.Store.Save(ctx, cluster, secret); err != nil {
		return err
	}
	s.drop(cluster.ID)
	return nil
}

// serverHosts are the cluster's servers the panel knows, the first first.
func serverHosts(cluster Cluster) []string {
	out := []string{cluster.HostID}
	for _, id := range cluster.ServerHosts {
		if id != "" && id != cluster.HostID {
			out = append(out, id)
		}
	}
	return out
}

// HAInfo reads every server's state, the snapshots and their schedule.
func (s *Service) HAInfo(ctx context.Context, user hosts.User, clusterID string) (HAInfo, error) {
	cluster, err := s.k3sServer(ctx, user, clusterID)
	if err != nil {
		return HAInfo{}, err
	}
	info := HAInfo{HA: cluster.HA, VIP: cluster.VIP, Snapshots: []EtcdSnapshot{}, Nodes: []ClusterNode{}}
	servers := serverHosts(cluster)
	info.Servers = make([]HAServer, len(servers))
	outputs := make([]string, len(servers))
	var wait sync.WaitGroup
	for index, hostID := range servers {
		wait.Add(1)
		go func() {
			defer wait.Done()
			script := haProbe
			if index == 0 {
				script = scriptLines(haProbe, snapshotList, listNodes)
				if cluster.VIP != "" {
					script = scriptLines(script, `echo "@@VIP $(curl -sk -m 5 https://`+cluster.VIP+`:6443/ping 2>/dev/null)"`)
				}
			}
			server := HAServer{HostID: hostID}
			result, err := s.Exec.Run(ctx, user, hostID, script, 45*time.Second)
			if err != nil {
				server.Message = err.Error()
			} else {
				server.Online = true
				server.K3s = outputValue(result.Output, "@@K3S")
				server.Leader = outputValue(result.Output, "@@LEADER") == "1"
				server.Node = outputValue(result.Output, "@@NODE")
				outputs[index] = result.Output
			}
			info.Servers[index] = server
		}()
	}
	wait.Wait()
	// The first server that answered tells about the cluster.
	for index, output := range outputs {
		if output == "" {
			continue
		}
		info.Datastore = outputValue(output, "@@DATASTORE")
		if index == 0 {
			info.Snapshots = parseSnapshots(output)
			info.Cron, info.Retention = parseSnapshotConfig(output)
			info.Nodes = parseNodes(output)
			info.VIPUp = outputValue(output, "@@VIP") == "pong"
		}
		break
	}
	return info, nil
}

func validVIP(vip string) bool {
	address, err := netip.ParseAddr(vip)
	return err == nil && address.Is4() && address.IsPrivate()
}

// StartHAEnable makes a single-server K3s cluster highly available.
func (s *Service) StartHAEnable(ctx context.Context, user hosts.User, clusterID string, params HAParams) (Task, error) {
	cluster, err := s.k3sServer(ctx, user, clusterID)
	if err != nil {
		return Task{}, err
	}
	params.VIP, params.Interface = strings.TrimSpace(params.VIP), strings.TrimSpace(params.Interface)
	if cluster.HA {
		return Task{}, fmt.Errorf("%w: the cluster is already highly available", ErrInvalid)
	}
	if !validVIP(params.VIP) || (params.Interface != "" && !interfaceName.MatchString(params.Interface)) {
		return Task{}, fmt.Errorf("%w: the virtual IP must be a free private IPv4 address on the nodes' network", ErrInvalid)
	}
	// etcd keeps working while a majority of its servers do: 3 or 5 servers
	// survive one or two failures, 2 or 4 no more than 1 or 3 would.
	if len(params.Servers) != 0 && len(params.Servers) != 2 && len(params.Servers) != 4 {
		return Task{}, fmt.Errorf("%w: a highly available cluster has 3 or 5 servers", ErrInvalid)
	}
	if len(params.Workers) > 20 {
		return Task{}, ErrInvalid
	}
	seen := map[string]bool{cluster.HostID: true}
	for _, hostID := range append(append([]string{}, params.Servers...), params.Workers...) {
		if hostID == "" || seen[hostID] {
			return Task{}, fmt.Errorf("%w: each node needs its own host", ErrInvalid)
		}
		seen[hostID] = true
		if _, err := s.Hosts.AuthorizeHost(user, hostID); err != nil {
			return Task{}, ErrDenied
		}
	}
	return s.startTask(ctx, user, cluster, "ha-enable", "启用高可用 "+params.VIP, params, false, "ha")
}

func (s *Service) StartEtcdSnapshot(ctx context.Context, user hosts.User, clusterID string) (Task, error) {
	cluster, err := s.haCluster(ctx, user, clusterID)
	if err != nil {
		return Task{}, err
	}
	return s.startTask(ctx, user, cluster, "etcd-snapshot", "etcd 快照", etcdSnapshotParams{}, false, "etcd")
}

func (s *Service) StartEtcdSchedule(ctx context.Context, user hosts.User, clusterID string, params EtcdScheduleParams) (Task, error) {
	cluster, err := s.haCluster(ctx, user, clusterID)
	if err != nil {
		return Task{}, err
	}
	fields := strings.Fields(params.Cron)
	valid := len(fields) == 5 && params.Retention >= 1 && params.Retention <= 100
	for _, field := range fields {
		valid = valid && cronField.MatchString(field)
	}
	if !valid {
		return Task{}, fmt.Errorf("%w: a schedule is five cron fields and 1 to 100 snapshots kept", ErrInvalid)
	}
	params.Cron = strings.Join(fields, " ")
	return s.startTask(ctx, user, cluster, "etcd-schedule", "etcd 快照计划", params, false, "etcd", "ha")
}

func (s *Service) StartEtcdRestore(ctx context.Context, user hosts.User, clusterID string, params EtcdRestoreParams) (Task, error) {
	cluster, err := s.haCluster(ctx, user, clusterID)
	if err != nil {
		return Task{}, err
	}
	if !snapshotName.MatchString(params.Snapshot) {
		return Task{}, ErrInvalid
	}
	return s.startTask(ctx, user, cluster, "etcd-restore", "从 etcd 快照恢复 "+params.Snapshot, params, true, "etcd", "ha")
}

func (s *Service) haCluster(ctx context.Context, user hosts.User, clusterID string) (Cluster, error) {
	cluster, err := s.k3sServer(ctx, user, clusterID)
	if err != nil {
		return Cluster{}, err
	}
	if !cluster.HA {
		return Cluster{}, fmt.Errorf("%w: enable high availability first (etcd)", ErrInvalid)
	}
	return cluster, nil
}

// ---- tasks ----

type haEnable struct{ params HAParams }

func (h *haEnable) steps() []string {
	steps := []string{"检查集群服务器和虚拟 IP", "改用内置 etcd 并重启 K3s", "部署 kube-vip 并等待虚拟 IP 可用"}
	for index := range h.params.Servers {
		steps = append(steps, fmt.Sprintf("加入第 %d 台控制节点", index+2))
	}
	for index := range h.params.Workers {
		steps = append(steps, fmt.Sprintf("加入第 %d 个工作节点", index+1))
	}
	return steps
}

// join runs a whole node-join for one host as one step of this task.
func (h *haEnable) join(ctx context.Context, t *taskContext, hostID, role string) error {
	for _, key := range []string{"node", "token", "version", "cgroupV1"} {
		delete(t.task.Data, key)
	}
	join := &nodeJoin{params: JoinParams{HostID: hostID, Address: t.cluster.VIP, Role: role}}
	for step := range join.steps() {
		if err := join.run(ctx, t, step); err != nil {
			return err
		}
	}
	return nil
}

func (h *haEnable) pointOfNoReturn() int { return 1 }

func (h *haEnable) rollback(context.Context, *taskContext) error { return nil }

func (h *haEnable) run(ctx context.Context, t *taskContext, step int) error {
	exec, vip := t.service.Exec, h.params.VIP
	if step >= 3 {
		index := step - 3
		if index < len(h.params.Servers) {
			return h.join(ctx, t, h.params.Servers[index], "server")
		}
		return h.join(ctx, t, h.params.Workers[index-len(h.params.Servers)], "")
	}
	switch step {
	case 0:
		result, err := exec.Run(ctx, t.user, t.cluster.HostID, scriptLines(
			`systemctl is-active -q k3s || { echo "@@ERROR notrunning"; exit 3; }`,
			`command -v ip >/dev/null 2>&1 || { echo "@@ERROR ip"; exit 3; }`,
			`ip -o -4 addr show | grep -q " `+vip+`/" && { echo "@@ERROR taken"; exit 3; }`,
			`ping -c 2 -W 1 `+vip+` >/dev/null 2>&1 && { echo "@@ERROR answers"; exit 3; }`,
			routeTo(vip),
			`echo "@@NIF $NIF"; echo "@@NIP $NIP"`,
			`echo "@@VERSION $(/usr/local/bin/k3s --version | head -n1 | awk '{print $3}')"`,
			`/usr/local/bin/k3s kubectl get nodes -l node-role.kubernetes.io/control-plane=true --no-headers 2>/dev/null | wc -l | sed 's/^/@@SERVERS /'`,
		), time.Minute)
		if err != nil {
			return fmt.Errorf("无法在集群服务器上执行：%w", err)
		}
		switch outputValue(result.Output, "@@ERROR") {
		case "notrunning":
			return fmt.Errorf("集群服务器上的 K3s 没有运行")
		case "ip":
			return fmt.Errorf("集群服务器缺少 ip 命令（iproute2）")
		case "taken", "answers":
			return fmt.Errorf("虚拟 IP %s 已被占用，请换一个同网段里没人用的地址", vip)
		}
		if outputValue(result.Output, "@@SERVERS") != "1" {
			return fmt.Errorf("集群已有多个控制节点，无法用这个方式启用高可用")
		}
		if h.params.Interface == "" && outputValue(result.Output, "@@NIF") == "" {
			return fmt.Errorf("集群服务器上没有到 %s 的路由；虚拟 IP 要和节点在同一网段", vip)
		}
		t.task.Data["version"] = outputValue(result.Output, "@@VERSION")
		t.logf("服务器经 %s（%s）连到虚拟 IP 所在网段，K3s %s", outputValue(result.Output, "@@NIF"), outputValue(result.Output, "@@NIP"), t.task.Data["version"])
	case 1:
		t.logf("正在把数据迁到内置 etcd 并重启 K3s（API 会中断一两分钟）")
		result, err := exec.Run(ctx, t.user, t.cluster.HostID, HAEnableScript(vip, h.params.Interface), 10*time.Minute)
		if err != nil {
			return fmt.Errorf("执行失败：%w", err)
		}
		switch outputValue(result.Output, "@@ERROR") {
		case "route":
			return fmt.Errorf("服务器上没有到 %s 的路由", vip)
		case "iface":
			return fmt.Errorf("服务器上没有网卡 %s 或它没有 IPv4 地址", h.params.Interface)
		case "restart":
			return fmt.Errorf("K3s 重启失败：\n%s", tailLines(result.Output, 20))
		}
		if !strings.Contains(result.Output, "@@READY") {
			return fmt.Errorf("K3s 5 分钟内没有在 etcd 上就绪：\n%s", tailLines(result.Output, 20))
		}
		cluster, _, err := t.service.Store.Get(ctx, t.cluster.ID)
		if err != nil {
			return err
		}
		cluster.HA, cluster.VIP, cluster.ServerHosts = true, vip, []string{cluster.HostID}
		if err := t.service.saveCluster(ctx, cluster); err != nil {
			return err
		}
		t.cluster = cluster
		t.logf("K3s 已运行在内置 etcd 上")
	case 2:
		// The image comes over the network: on a slow line that takes a
		// while, so the wait is long and says how it goes.
		start := time.Now()
		deadline, reported, pullFailedSince := start.Add(25*time.Minute), start, time.Time{}
		for {
			result, err := exec.Run(ctx, t.user, t.cluster.HostID, scriptLines(
				`echo "@@VIP $(curl -sk -m 5 https://`+vip+`:6443/ping 2>/dev/null)"`,
				`echo "@@POD $(/usr/local/bin/k3s kubectl -n kube-system get pods -l app.kubernetes.io/name=kube-vip --no-headers 2>/dev/null | awk '{print $3}' | head -n1)"`,
			), time.Minute)
			if err == nil && outputValue(result.Output, "@@VIP") == "pong" {
				t.logf("虚拟 IP %s 已可用：其他服务器和工作节点通过它加入", vip)
				return nil
			}
			pod := outputValue(result.Output, "@@POD")
			if pod == "ErrImagePull" || pod == "ImagePullBackOff" {
				if pullFailedSince.IsZero() {
					pullFailedSince = time.Now()
				}
			} else {
				pullFailedSince = time.Time{}
			}
			if time.Since(reported) >= 2*time.Minute {
				reported = time.Now()
				t.logf("已等待 %d 分钟，kube-vip：%s", int(time.Since(start).Minutes()), nonEmpty(pod, "未创建"))
			}
			// Kept failing to pull for five minutes: the node cannot get it.
			if (!pullFailedSince.IsZero() && time.Since(pullFailedSince) > 5*time.Minute) || time.Now().After(deadline) || t.cancelled() {
				break
			}
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-time.After(10 * time.Second):
			}
		}
		logs, _ := exec.Run(ctx, t.user, t.cluster.HostID, `/usr/local/bin/k3s kubectl -n kube-system get pods -l app.kubernetes.io/name=kube-vip -o wide 2>&1 | tail -n 5; /usr/local/bin/k3s kubectl -n kube-system describe pods -l app.kubernetes.io/name=kube-vip 2>&1 | sed -n '/^Events:/,$p' | tail -n 6 | cut -c1-240; /usr/local/bin/k3s kubectl -n kube-system logs ds/kube-vip --tail 15 2>&1 | cut -c1-240`, time.Minute)
		return fmt.Errorf("虚拟 IP %s %d 分钟内没有应答（镜像 %s 可能拉不下来）。kube-vip 状态：\n%s", vip, int(time.Since(start).Minutes()), kubeVIPImage, logs.Output)
	}
	return nil
}

type etcdSnapshotNow struct{}

func (e *etcdSnapshotNow) steps() []string {
	return []string{"在集群服务器上保存 etcd 快照"}
}

func (e *etcdSnapshotNow) pointOfNoReturn() int { return 0 }

func (e *etcdSnapshotNow) rollback(context.Context, *taskContext) error { return nil }

func (e *etcdSnapshotNow) run(ctx context.Context, t *taskContext, _ int) error {
	result, err := t.service.Exec.Run(ctx, t.user, t.cluster.HostID, `/usr/local/bin/k3s etcd-snapshot save --name server-panel 2>&1 | tail -n 3; echo "@@CODE $?"`, 5*time.Minute)
	if err != nil {
		return fmt.Errorf("执行失败：%w", err)
	}
	if !strings.Contains(result.Output, "Snapshot") && !strings.Contains(result.Output, "snapshot") {
		return fmt.Errorf("快照没有保存：\n%s", tailLines(result.Output, 10))
	}
	t.logf("%s", tailLines(strings.ReplaceAll(result.Output, "@@CODE 0", ""), 3))
	return nil
}

// etcdSchedule writes the snapshot schedule on every server and restarts
// them one at a time; the VIP keeps the API up meanwhile.
type etcdSchedule struct{ params EtcdScheduleParams }

func (e *etcdSchedule) steps() []string {
	return []string{"在每台服务器上写入快照计划并逐台重启"}
}

func (e *etcdSchedule) pointOfNoReturn() int { return 0 }

func (e *etcdSchedule) rollback(context.Context, *taskContext) error { return nil }

func (e *etcdSchedule) run(ctx context.Context, t *taskContext, _ int) error {
	for _, hostID := range serverHosts(t.cluster) {
		result, err := t.service.Exec.Run(ctx, t.user, hostID, scriptLines(
			`mkdir -p /etc/rancher/k3s/config.yaml.d`,
			`printf 'etcd-snapshot-schedule-cron: "%s"\netcd-snapshot-retention: %s\n' '`+e.params.Cron+`' `+strconv.Itoa(e.params.Retention)+` > `+snapshotConfig,
			`systemctl restart k3s || { echo "@@ERROR restart"; exit 4; }`,
			`for i in $(seq 1 60); do /usr/local/bin/k3s kubectl get --raw /readyz >/dev/null 2>&1 && { echo "@@READY"; break; }; sleep 5; done`,
			`echo "@@NODE $(hostname)"`,
		), 8*time.Minute)
		if err != nil {
			return fmt.Errorf("无法在服务器上执行：%w", err)
		}
		if !strings.Contains(result.Output, "@@READY") {
			return fmt.Errorf("%s 重启后没有就绪：\n%s", outputValue(result.Output, "@@NODE"), tailLines(result.Output, 10))
		}
		t.logf("%s：快照计划已更新", outputValue(result.Output, "@@NODE"))
	}
	return nil
}

// etcdRestore resets the cluster to a snapshot: every server stops, the
// first restores the snapshot and starts alone, and the others drop their
// etcd data and join it again.
type etcdRestore struct{ params EtcdRestoreParams }

func (e *etcdRestore) steps() []string {
	return []string{"检查快照", "停止所有服务器上的 K3s", "在保存快照的服务器上恢复", "其他服务器重新加入", "等待所有节点就绪"}
}

func (e *etcdRestore) pointOfNoReturn() int { return 1 }

func (e *etcdRestore) rollback(context.Context, *taskContext) error { return nil }

func (e *etcdRestore) run(ctx context.Context, t *taskContext, step int) error {
	exec := t.service.Exec
	servers := serverHosts(t.cluster)
	// first restores the snapshot; the others join it again.
	first := t.task.Data["first"]
	if first == "" {
		first = t.cluster.HostID
	}
	others := []string{}
	for _, hostID := range servers {
		if hostID != first {
			others = append(others, hostID)
		}
	}
	switch step {
	case 0:
		result, err := exec.Run(ctx, t.user, t.cluster.HostID, snapshotList, time.Minute)
		if err != nil {
			return fmt.Errorf("无法读取快照：%w", err)
		}
		for _, snapshot := range parseSnapshots(result.Output) {
			if snapshot.Name == e.params.Snapshot {
				location := strings.TrimPrefix(snapshot.Location, "file://")
				if !strings.HasPrefix(location, "/") || strings.ContainsAny(location, "'\n") {
					return fmt.Errorf("快照 %s 不在本机磁盘上（%s），这里只能恢复本机快照", snapshot.Name, snapshot.Location)
				}
				// Each server keeps its own snapshots: the one holding it restores first.
				for _, hostID := range servers {
					if check, err := exec.Run(ctx, t.user, hostID, `[ -f '`+location+`' ] && echo "@@HERE"`, time.Minute); err == nil && strings.Contains(check.Output, "@@HERE") {
						t.task.Data["first"] = hostID
						break
					}
				}
				if t.task.Data["first"] == "" {
					return fmt.Errorf("快照 %s 不在任何一台服务器的磁盘上", snapshot.Name)
				}
				t.task.Data["path"] = location
				for _, hostID := range servers {
					if _, err := exec.Run(ctx, t.user, hostID, `true`, 30*time.Second); err != nil {
						return fmt.Errorf("有服务器连不上（%s），恢复需要所有服务器都在线", hostID)
					}
				}
				t.logf("快照 %s，%d 台服务器", snapshot.Name, len(servers))
				return nil
			}
		}
		return fmt.Errorf("集群里没有快照 %s", e.params.Snapshot)
	case 1:
		for index := len(servers) - 1; index >= 0; index-- {
			if _, err := exec.Run(ctx, t.user, servers[index], `systemctl stop k3s; /usr/local/bin/k3s-killall.sh >/dev/null 2>&1; true`, 3*time.Minute); err != nil {
				return fmt.Errorf("停止 K3s 失败：%w", err)
			}
		}
		t.logf("所有服务器上的 K3s 已停止")
	case 2:
		path := t.task.Data["path"]
		result, err := exec.Run(ctx, t.user, first, scriptLines(
			`/usr/local/bin/k3s server --cluster-reset --cluster-reset-restore-path='`+path+`' > /tmp/server-panel-restore.log 2>&1; echo "@@CODE $?"`,
			`tail -n 5 /tmp/server-panel-restore.log | cut -c1-240`,
			`systemctl start k3s || { echo "@@ERROR start"; exit 4; }`,
			`for i in $(seq 1 60); do /usr/local/bin/k3s kubectl get --raw /readyz >/dev/null 2>&1 && { echo "@@READY"; break; }; sleep 5; done`,
		), 15*time.Minute)
		if err != nil {
			return fmt.Errorf("恢复失败：%w", err)
		}
		if !strings.Contains(result.Output, "@@READY") {
			return fmt.Errorf("保存快照的服务器恢复后没有就绪：\n%s", tailLines(result.Output, 12))
		}
		t.logf("保存快照的服务器已恢复")
	case 3:
		// Right after a reset the VIP may not be served yet, so the others join through
		// the first server's own address with a temporary drop-in (later files win).
		address, err := exec.Run(ctx, t.user, first, `sed -n 's/^node-ip: *"\{0,1\}\([^"]*\)"\{0,1\} *$/\1/p' `+haConfigFile+` | head -n 1`, time.Minute)
		if err != nil {
			return fmt.Errorf("读取保存快照的服务器地址失败：%w", err)
		}
		firstIP := strings.TrimSpace(address.Output)
		if _, err := netip.ParseAddr(firstIP); err != nil {
			return fmt.Errorf("读取保存快照的服务器地址失败：%q", firstIP)
		}
		override := "/etc/rancher/k3s/config.yaml.d/45-server-panel-restore.yaml"
		for _, hostID := range others {
			result, err := exec.Run(ctx, t.user, hostID, scriptLines(
				`rm -rf /var/lib/rancher/k3s/server/db`,
				`printf 'server: "https://%s:6443"\n' '`+firstIP+`' > `+override,
				`systemctl reset-failed k3s >/dev/null 2>&1; systemctl start k3s >/dev/null 2>&1 || true`,
				`for i in $(seq 1 120); do /usr/local/bin/k3s kubectl get --raw /readyz >/dev/null 2>&1 && { echo "@@READY"; break; }; sleep 5; done`,
				`rm -f `+override,
				`/usr/local/bin/k3s kubectl get --raw /readyz >/dev/null 2>&1 || journalctl -u k3s -n 8 --no-pager -o cat | cut -c1-240`,
				`echo "@@NODE $(hostname)"`,
			), 12*time.Minute)
			if err != nil {
				return fmt.Errorf("服务器重新加入失败：%w", err)
			}
			if !strings.Contains(result.Output, "@@READY") {
				return fmt.Errorf("%s 没有重新加入：\n%s", outputValue(result.Output, "@@NODE"), tailLines(result.Output, 10))
			}
			t.logf("%s 已重新加入", outputValue(result.Output, "@@NODE"))
		}
	case 4:
		deadline := time.Now().Add(6 * time.Minute)
		for {
			result, err := exec.Run(ctx, t.user, first, listNodes, time.Minute)
			if err == nil {
				nodes := parseNodes(result.Output)
				ready := 0
				for _, node := range nodes {
					if node.Status == "Ready" {
						ready++
					}
				}
				if len(nodes) > 0 && ready == len(nodes) {
					t.logf("%d 个节点都已就绪", ready)
					return nil
				}
			}
			if time.Now().After(deadline) || t.cancelled() {
				return fmt.Errorf("恢复后 6 分钟内仍有节点没有就绪")
			}
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-time.After(10 * time.Second):
			}
		}
	}
	return nil
}

// addServerHost records a server that joined; the dialer and the HA view
// then know it.
func (s *Service) addServerHost(ctx context.Context, t *taskContext, hostID string) error {
	cluster, _, err := s.Store.Get(ctx, t.cluster.ID)
	if err != nil {
		return err
	}
	if !containsString(cluster.ServerHosts, hostID) {
		cluster.ServerHosts = append(serverHosts(cluster), hostID)
	}
	if err := s.saveCluster(ctx, cluster); err != nil {
		return err
	}
	t.cluster = cluster
	t.logf("已登记为集群的控制节点（共 %d 台）", len(cluster.ServerHosts))
	return nil
}

func (s *Service) removeServerHost(ctx context.Context, t *taskContext, hostID string) error {
	cluster, _, err := s.Store.Get(ctx, t.cluster.ID)
	if err != nil {
		return err
	}
	kept := []string{}
	for _, id := range serverHosts(cluster) {
		if id != hostID {
			kept = append(kept, id)
		}
	}
	cluster.ServerHosts = kept
	if err := s.saveCluster(ctx, cluster); err != nil {
		return err
	}
	t.cluster = cluster
	t.logf("剩余 %d 台控制节点", len(kept))
	return nil
}

// liveFirst puts a server that answers first: while the first server's
// host is away, an HA cluster is managed through another server. The
// stored record keeps its order.
func (s *Service) liveFirst(ctx context.Context, user hosts.User, cluster Cluster) Cluster {
	if !cluster.HA || len(cluster.ServerHosts) < 2 || s.Exec == nil {
		return cluster
	}
	servers := serverHosts(cluster)
	for _, hostID := range servers {
		probe, cancel := context.WithTimeout(ctx, 20*time.Second)
		result, err := s.Exec.Run(probe, user, hostID, `systemctl is-active -q k3s && echo "@@UP"`, 15*time.Second)
		cancel()
		if err != nil || !strings.Contains(result.Output, "@@UP") {
			continue
		}
		if hostID != cluster.HostID {
			ordered := []string{hostID}
			for _, id := range servers {
				if id != hostID {
					ordered = append(ordered, id)
				}
			}
			cluster.HostID, cluster.ServerHosts = hostID, ordered
		}
		return cluster
	}
	return cluster
}
