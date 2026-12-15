package k8s

import (
	"context"
	"fmt"
	"net/url"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/cmdledger"
	"github.com/dapenginfo/server-panel-v4/internal/hosts"
)

// Claim is one PVC with what uses it and how full it is.
type Claim struct {
	Namespace    string   `json:"namespace"`
	Name         string   `json:"name"`
	Phase        string   `json:"phase"`
	Requested    string   `json:"requested"`
	Capacity     string   `json:"capacity,omitempty"`
	Class        string   `json:"class,omitempty"`
	AccessModes  []string `json:"accessModes"`
	Volume       string   `json:"volume,omitempty"`
	Pods         []string `json:"pods"`
	Owner        string   `json:"owner,omitempty"` // StatefulSet/name when created from a claim template
	Leftover     bool     `json:"leftover,omitempty"`
	UsedBytes    int64    `json:"usedBytes,omitempty"`
	UsageSource  string   `json:"usageSource,omitempty"` // agent | node | prometheus | none
	UsagePercent float64  `json:"usagePercent,omitempty"`
	Expandable   bool     `json:"expandable"`
}

// Volume is one PV.
type Volume struct {
	Name          string `json:"name"`
	Phase         string `json:"phase"`
	Capacity      string `json:"capacity"`
	Class         string `json:"class,omitempty"`
	ReclaimPolicy string `json:"reclaimPolicy"`
	Claim         string `json:"claim,omitempty"`
	Driver        string `json:"driver"`
	Node          string `json:"node,omitempty"`
	Path          string `json:"path,omitempty"`
}

// StorageMap is the storage page: classes, volumes, claims and mounts.
type StorageMap struct {
	Classes []StorageClass `json:"classes"`
	Volumes []Volume       `json:"volumes"`
	Claims  []Claim        `json:"claims"`
	// Disks is the free space on the node paths that hold local volumes.
	Disks  []Disk   `json:"disks,omitempty"`
	Notes  []string `json:"notes,omitempty"`
	Errors []string `json:"errors,omitempty"`
	// Unmeasured counts node-local claims without usage; CanMeasure: an
	// administrator may measure them with a pod on each node.
	Unmeasured int  `json:"unmeasured,omitempty"`
	CanMeasure bool `json:"canMeasure,omitempty"`
}

// Disk is a filesystem on the cluster node.
type Disk struct {
	Path      string `json:"path"`
	Total     int64  `json:"total"`
	Available int64  `json:"available"`
}

type usageEntry struct {
	at    time.Time
	used  map[string]int64
	disks []Disk
}

var usageCache sync.Map // cluster ID -> usageEntry

var safePath = regexp.MustCompile(`^/[A-Za-z0-9/_.-]{1,250}$`)

// Storage reads the storage map as the user and adds real usage for
// node-local volumes, measured on the node through the Agent (kubelet does
// not report usage for local-path or hostPath volumes).
func (s *Service) Storage(ctx context.Context, user hosts.User, clusterID string, refresh, measure bool) (StorageMap, error) {
	cluster, err := s.Cluster(ctx, user, clusterID)
	if err != nil {
		return StorageMap{}, err
	}
	client, err := s.client(ctx, cluster)
	if err != nil {
		return StorageMap{}, err
	}
	// Volumes are cluster-wide: a member sees those of its projects' claims.
	all, projects := s.visibleNamespaces(ctx, user, cluster)
	as := s.Identity(ctx, user)
	out := StorageMap{Classes: []StorageClass{}, Volumes: []Volume{}, Claims: []Claim{}}
	var mu sync.Mutex
	read := func(name string, target *list) func() {
		return func() {
			resource, _ := LookupResource(name)
			if err := client.Do(ctx, Request{Path: resource.Path("", ""), Query: url.Values{"limit": {"2000"}}, As: as}, target); err != nil {
				mu.Lock()
				out.Errors = append(out.Errors, name+": "+translate(err).Error())
				mu.Unlock()
			}
		}
	}
	var classes, volumes, claims, pods, sets list
	var reported map[string]claimUsage
	concurrently(read("storageclasses", &classes), read("persistentvolumes", &volumes), read("persistentvolumeclaims", &claims), read("pods", &pods), read("statefulsets", &sets),
		func() { reported = s.promUsage(ctx, client, cluster) })

	expandable := map[string]bool{}
	for _, item := range classes.Items {
		class := StorageClass{Name: str(item, "metadata", "name"), Provisioner: str(item, "provisioner"), ReclaimPolicy: str(item, "reclaimPolicy"), BindingMode: str(item, "volumeBindingMode")}
		class.Default = str(item, "metadata", "annotations", "storageclass.kubernetes.io/is-default-class") == "true"
		class.Expandable, _ = item["allowVolumeExpansion"].(bool)
		expandable[class.Name] = class.Expandable
		out.Classes = append(out.Classes, class)
	}
	paths := map[string]string{} // PV name -> local path
	nodes := map[string]string{} // PV name -> its node
	for _, item := range volumes.Items {
		volume := Volume{Name: str(item, "metadata", "name"), Phase: str(item, "status", "phase"), Capacity: str(item, "spec", "capacity", "storage"), Class: str(item, "spec", "storageClassName"), ReclaimPolicy: str(item, "spec", "persistentVolumeReclaimPolicy")}
		if ref := str(item, "spec", "claimRef", "name"); ref != "" {
			volume.Claim = str(item, "spec", "claimRef", "namespace") + "/" + ref
		}
		switch {
		case dig(item, "spec", "csi") != nil:
			volume.Driver = str(item, "spec", "csi", "driver")
		case dig(item, "spec", "hostPath") != nil:
			volume.Driver, volume.Path = "hostPath", str(item, "spec", "hostPath", "path")
		case dig(item, "spec", "local") != nil:
			volume.Driver, volume.Path = "local", str(item, "spec", "local", "path")
		case dig(item, "spec", "nfs") != nil:
			volume.Driver = "nfs"
		default:
			volume.Driver = "other"
		}
		terms, _ := dig(item, "spec", "nodeAffinity", "required", "nodeSelectorTerms").([]any)
		for _, term := range terms {
			expressions, _ := term.(map[string]any)["matchExpressions"].([]any)
			for _, entry := range expressions {
				expression, _ := entry.(map[string]any)
				if values, _ := expression["values"].([]any); len(values) > 0 && strings.HasSuffix(str(expression, "key"), "hostname") {
					volume.Node, _ = values[0].(string)
				}
			}
		}
		if volume.Path != "" && safePath.MatchString(volume.Path) {
			paths[volume.Name], nodes[volume.Name] = volume.Path, volume.Node
		}
		if claimNamespace, _, _ := strings.Cut(volume.Claim, "/"); all || contains(projects, claimNamespace) {
			out.Volumes = append(out.Volumes, volume)
		}
	}
	mounts := map[string][]string{}
	for _, pod := range pods.Items {
		for _, name := range claimNames(map[string]any{"kind": "Pod", "spec": pod["spec"]}) {
			key := str(pod, "metadata", "namespace") + "/" + name
			mounts[key] = append(mounts[key], str(pod, "metadata", "name"))
		}
	}
	// Claims created from a StatefulSet's claim templates are named
	// <template>-<set>-<ordinal>; ordinals at or above the replica count are
	// left over after a scale-down.
	type template struct {
		set      string
		replicas int
	}
	templates := map[string]template{}
	for _, set := range sets.Items {
		claimTemplates, _ := dig(set, "spec", "volumeClaimTemplates").([]any)
		for _, entry := range claimTemplates {
			name := str(entry.(map[string]any), "metadata", "name")
			templates[str(set, "metadata", "namespace")+"/"+name+"-"+str(set, "metadata", "name")+"-"] = template{set: str(set, "metadata", "name"), replicas: intOf(dig(set, "spec", "replicas"), 1)}
		}
	}
	usage := s.localUsage(ctx, user, cluster, paths, refresh)
	if usage != nil {
		out.Disks = usage.disks
	}
	// Node-local paths the Agent could not measure (other nodes, imported
	// clusters): measured on request with a pod on their node.
	unmeasured := map[string][]string{} // node -> paths
	for name, path := range paths {
		if usage != nil {
			if _, ok := usage.used[path]; ok {
				continue
			}
		}
		if node := nodes[name]; node != "" && !contains(unmeasured[node], path) {
			unmeasured[node] = append(unmeasured[node], path)
		}
	}
	measured := cachedNodeUsage(cluster.ID)
	if measure && user.Role == RoleAdmin && len(unmeasured) > 0 {
		var problems []string
		measured, problems = s.measureNodes(ctx, client, cluster.ID, unmeasured)
		out.Errors = append(out.Errors, problems...)
		outcome := "success"
		if len(problems) > 0 {
			outcome = "failed"
		}
		s.audit(ctx, user, "k8s.storage.measure", cluster, outcome, fmt.Sprintf("measuring pods on %d nodes", len(unmeasured)))
	}
	if measured != nil {
		out.Disks = append(out.Disks, measured.disks...)
	}
	byVolume := map[string]Volume{}
	for _, volume := range out.Volumes {
		byVolume[volume.Name] = volume
	}
	for _, item := range claims.Items {
		claim := Claim{Namespace: str(item, "metadata", "namespace"), Name: str(item, "metadata", "name"), Phase: str(item, "status", "phase"),
			Requested: str(item, "spec", "resources", "requests", "storage"), Capacity: str(item, "status", "capacity", "storage"),
			Class: str(item, "spec", "storageClassName"), Volume: str(item, "spec", "volumeName"), AccessModes: []string{}, Pods: []string{}}
		modes, _ := dig(item, "spec", "accessModes").([]any)
		for _, mode := range modes {
			claim.AccessModes = append(claim.AccessModes, fmt.Sprint(mode))
		}
		key := claim.Namespace + "/" + claim.Name
		claim.Pods = append(claim.Pods, mounts[key]...)
		sort.Strings(claim.Pods)
		for prefix, set := range templates {
			if ordinal, ok := strings.CutPrefix(key, prefix); ok {
				if number, err := strconv.Atoi(ordinal); err == nil {
					claim.Owner = "StatefulSet/" + set.set
					claim.Leftover = number >= set.replicas
				}
			}
		}
		claim.Expandable = expandable[claim.Class]
		claim.UsageSource = "none"
		setUsage := func(used int64, source string, size int64) {
			claim.UsedBytes, claim.UsageSource = used, source
			if size == 0 {
				size = quantityBytes(claim.Capacity)
			}
			if size == 0 {
				size = quantityBytes(claim.Requested)
			}
			if size > 0 {
				claim.UsagePercent = float64(used) * 100 / float64(size)
			}
		}
		path := byVolume[claim.Volume].Path
		if claim.Volume != "" && path != "" {
			if used, ok := usage.lookup(path); ok {
				setUsage(used, "agent", 0)
			} else if used, ok := measured.lookup(path); ok {
				setUsage(used, "node", 0)
			}
		}
		if reportedUsage, ok := reported[key]; ok && claim.UsageSource == "none" {
			setUsage(reportedUsage.used, "prometheus", reportedUsage.capacity)
		}
		if claim.UsageSource == "none" && claim.Volume != "" && path != "" {
			out.Unmeasured++
			out.CanMeasure = out.CanMeasure || user.Role == RoleAdmin && nodes[claim.Volume] != ""
		}
		out.Claims = append(out.Claims, claim)
	}
	sort.Slice(out.Claims, func(i, j int) bool {
		return out.Claims[i].Namespace+"/"+out.Claims[i].Name < out.Claims[j].Namespace+"/"+out.Claims[j].Name
	})
	if out.Unmeasured > 0 {
		out.Notes = append(out.Notes, "some node-local volumes have no usage yet; an administrator can measure them on their nodes")
	}
	return out, nil
}

// localUsage measures node-local volume paths on the cluster's host
// (cached for five minutes; du can take a while on large volumes).
func (s *Service) localUsage(ctx context.Context, user hosts.User, cluster Cluster, paths map[string]string, refresh bool) *usageEntry {
	if cluster.Mode != "agent" || s.Exec == nil || len(paths) == 0 {
		return nil
	}
	if cached, ok := usageCache.Load(cluster.ID); ok && !refresh {
		entry := cached.(usageEntry)
		if time.Since(entry.at) < 5*time.Minute {
			return &entry
		}
	}
	unique := map[string]bool{}
	for _, path := range paths {
		unique[path] = true
	}
	var script strings.Builder
	roots := map[string]bool{}
	for path := range unique {
		fmt.Fprintf(&script, "[ -d '%s' ] && echo \"@@USE $(du -sb -- '%s' 2>/dev/null | cut -f1) %s\"\n", path, path, path)
		roots[parentDir(path)] = true
	}
	for root := range roots {
		fmt.Fprintf(&script, "[ -d '%s' ] && df -B1 -P -- '%s' | awk 'NR==2{print \"@@DISK \"$2\" \"$4\" %s\"}'\n", root, root, root)
	}
	runCtx, cancel := context.WithTimeout(ctx, 90*time.Second)
	defer cancel()
	// Measuring is a read on the node; it runs as the panel (system), the
	// user's access to the cluster was checked by the caller.
	result, err := s.Exec.Run(cmdledger.WithRoutine(runCtx, true), hosts.User{ID: user.ID, Role: RoleAdmin}, cluster.HostID, script.String(), 90*time.Second)
	if err != nil {
		return nil
	}
	entry := usageEntry{at: time.Now(), used: map[string]int64{}}
	for _, line := range strings.Split(result.Output, "\n") {
		fields := strings.Fields(strings.TrimSpace(line))
		switch {
		case len(fields) == 3 && fields[0] == "@@USE":
			if value, err := strconv.ParseInt(fields[1], 10, 64); err == nil {
				entry.used[fields[2]] = value
			}
		case len(fields) == 4 && fields[0] == "@@DISK":
			total, _ := strconv.ParseInt(fields[1], 10, 64)
			available, _ := strconv.ParseInt(fields[2], 10, 64)
			entry.disks = append(entry.disks, Disk{Path: fields[3], Total: total, Available: available})
		}
	}
	usageCache.Store(cluster.ID, entry)
	return &entry
}

func (e *usageEntry) lookup(path string) (int64, bool) {
	if e == nil {
		return 0, false
	}
	used, ok := e.used[path]
	return used, ok
}

func parentDir(path string) string {
	if index := strings.LastIndex(strings.TrimRight(path, "/"), "/"); index > 0 {
		return path[:index]
	}
	return "/"
}

// quantityBytes parses a storage quantity ("10Gi", "500M").
func quantityBytes(quantity string) int64 {
	quantity = strings.TrimSpace(quantity)
	if quantity == "" {
		return 0
	}
	units := []struct {
		suffix string
		factor float64
	}{{"Ki", 1 << 10}, {"Mi", 1 << 20}, {"Gi", 1 << 30}, {"Ti", 1 << 40}, {"Pi", 1 << 50}, {"k", 1e3}, {"K", 1e3}, {"M", 1e6}, {"G", 1e9}, {"T", 1e12}, {"P", 1e15}}
	for _, unit := range units {
		if number, ok := strings.CutSuffix(quantity, unit.suffix); ok {
			value, err := strconv.ParseFloat(number, 64)
			if err != nil {
				return 0
			}
			return int64(value * unit.factor)
		}
	}
	value, _ := strconv.ParseFloat(quantity, 64)
	return int64(value)
}

// nodeDiskFreeMB is the free space where local volumes live on an Agent
// cluster's node (-1 when unknown).
func (s *Service) nodeDiskFreeMB(ctx context.Context, user hosts.User, cluster Cluster) int {
	if cluster.Mode != "agent" || s.Exec == nil {
		return -1
	}
	script := `for d in /var/lib/rancher/k3s/storage /opt/local-path-provisioner /var/lib/rancher /var/lib /; do if [ -d "$d" ]; then df -B1 -P -- "$d" | awk 'NR==2{print "@@FREE "$4}'; break; fi; done`
	result, err := s.Exec.Run(cmdledger.WithRoutine(ctx, true), hosts.User{ID: user.ID, Role: RoleAdmin}, cluster.HostID, script, 30*time.Second)
	if err != nil {
		return -1
	}
	for _, line := range strings.Split(result.Output, "\n") {
		if value, ok := strings.CutPrefix(strings.TrimSpace(line), "@@FREE "); ok {
			if free, err := strconv.ParseInt(value, 10, 64); err == nil {
				return int(free >> 20)
			}
		}
	}
	return -1
}
