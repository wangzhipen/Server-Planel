package k8s

import (
	"context"
	"fmt"
	"net/url"
	"strconv"
	"strings"
)

// capacityChecks are the business checks that need the cluster's state
// (design §4 step 5): node ports already taken, project quota headroom,
// and node selection no node satisfies. They read as the panel account;
// the user's own permissions were checked by the policy.
func (s *Service) capacityChecks(ctx context.Context, client *Client, objects []map[string]any, currents []map[string]any) []Finding {
	var out []Finding
	var services, nodes *list
	readServices := func() *list {
		if services == nil {
			services = &list{}
			_ = client.Do(ctx, Request{Path: "/api/v1/services", Query: url.Values{"limit": {"2000"}}}, services)
		}
		return services
	}
	readNodes := func() *list {
		if nodes == nil {
			nodes = &list{}
			_ = client.Do(ctx, Request{Path: "/api/v1/nodes"}, nodes)
		}
		return nodes
	}
	claimed := map[int]string{} // node ports in this submission
	for index, object := range objects {
		kind := str(object, "kind")
		namespace, name := str(object, "metadata", "namespace"), str(object, "metadata", "name")
		finding := func(code, zh, en string) Finding {
			return Finding{Index: index, Kind: kind, Namespace: namespace, Name: name, Code: code, Zh: zh, En: en}
		}
		if kind == "Service" {
			for _, entry := range anyList(dig(object, "spec", "ports")) {
				port := intOf(entry.(map[string]any)["nodePort"], 0)
				if port == 0 {
					continue
				}
				if port < 30000 || port > 32767 {
					out = append(out, finding("WARN_NODEPORT_RANGE", fmt.Sprintf("节点端口 %d 不在默认范围 30000–32767 内，集群通常会拒绝", port), fmt.Sprintf("node port %d is outside the default range 30000-32767", port)))
				}
				if other := nodePortOwner(readServices().Items, port, namespace, name); other != "" {
					out = append(out, finding("BLOCK_NODEPORT_TAKEN", fmt.Sprintf("节点端口 %d 已被服务 %s 使用", port, other), fmt.Sprintf("node port %d is already used by service %s", port, other)))
				} else if previous, ok := claimed[port]; ok && previous != namespace+"/"+name {
					out = append(out, finding("BLOCK_NODEPORT_TAKEN", fmt.Sprintf("节点端口 %d 在这次提交里用了两次（%s）", port, previous), fmt.Sprintf("node port %d is used twice in this change (%s)", port, previous)))
				}
				claimed[port] = namespace + "/" + name
			}
		}
		specs := podSpecs(object)
		if len(specs) == 0 {
			continue
		}
		spec := specs[0]
		if selector, _ := spec["nodeSelector"].(map[string]any); len(selector) > 0 || len(anyList(spec["tolerations"])) > 0 {
			if code, zh, en := placementProblem(readNodes().Items, spec); code != "" {
				out = append(out, finding(code, zh, en))
			}
		}
		out = append(out, s.quotaFindings(ctx, client, object, currents[index], len(readNodes().Items), finding)...)
	}
	return out
}

// nodePortOwner names the other service using a node port.
func nodePortOwner(services []map[string]any, port int, namespace, name string) string {
	for _, service := range services {
		owner := str(service, "metadata", "namespace") + "/" + str(service, "metadata", "name")
		if owner == namespace+"/"+name {
			continue
		}
		for _, entry := range anyList(dig(service, "spec", "ports")) {
			if intOf(entry.(map[string]any)["nodePort"], 0) == port {
				return owner
			}
		}
	}
	return ""
}

// placementProblem reports a node selection no node satisfies: no node has
// the labels, or every such node has a taint the pod does not tolerate.
func placementProblem(nodes []map[string]any, spec map[string]any) (string, string, string) {
	if len(nodes) == 0 {
		return "", "", ""
	}
	selector, _ := spec["nodeSelector"].(map[string]any)
	var matching []map[string]any
	for _, node := range nodes {
		ok := true
		for key, want := range selector {
			if str(node, "metadata", "labels", key) != fmt.Sprint(want) {
				ok = false
			}
		}
		if ok {
			matching = append(matching, node)
		}
	}
	if len(matching) == 0 {
		var wanted []string
		for key, value := range selector {
			wanted = append(wanted, fmt.Sprintf("%s=%v", key, value))
		}
		return "WARN_NO_MATCHING_NODE", "没有节点带有标签 " + strings.Join(wanted, ", ") + "，Pod 会一直等待调度", "no node has the labels " + strings.Join(wanted, ", ") + "; pods will stay pending"
	}
	for _, node := range matching {
		if schedulable(node, anyList(spec["tolerations"])) {
			return "", "", ""
		}
	}
	return "WARN_TAINTED_NODES", "符合条件的节点都有 Pod 没有容忍的污点，Pod 会一直等待调度", "every matching node has a taint the pod does not tolerate; pods will stay pending"
}

// schedulable: the node is not cordoned and every NoSchedule/NoExecute
// taint on it is tolerated.
func schedulable(node map[string]any, tolerations []any) bool {
	if unschedulable, _ := dig(node, "spec", "unschedulable").(bool); unschedulable {
		return false
	}
	for _, entry := range anyList(dig(node, "spec", "taints")) {
		taint := entry.(map[string]any)
		effect := str(taint, "effect")
		if effect != "NoSchedule" && effect != "NoExecute" {
			continue
		}
		tolerated := false
		for _, item := range tolerations {
			toleration, _ := item.(map[string]any)
			keyMatches := str(toleration, "key") == "" && str(toleration, "operator") == "Exists" || str(toleration, "key") == str(taint, "key")
			valueMatches := str(toleration, "operator") == "Exists" || str(toleration, "value") == str(taint, "value")
			effectMatches := str(toleration, "effect") == "" || str(toleration, "effect") == effect
			if keyMatches && valueMatches && effectMatches {
				tolerated = true
			}
		}
		if !tolerated {
			return false
		}
	}
	return true
}

// quotaFindings compares what a workload adds against its project's quota:
// pods would be refused one by one at creation, long after the change
// looked fine.
func (s *Service) quotaFindings(ctx context.Context, client *Client, object, current map[string]any, nodeCount int, finding func(code, zh, en string) Finding) []Finding {
	namespace := str(object, "metadata", "namespace")
	if namespace == "" {
		return nil
	}
	var quotas list
	if client.Do(ctx, Request{Path: "/api/v1/namespaces/" + namespace + "/resourcequotas"}, &quotas) != nil || len(quotas.Items) == 0 {
		return nil
	}
	var limits list
	_ = client.Do(ctx, Request{Path: "/api/v1/namespaces/" + namespace + "/limitranges"}, &limits)
	defaults := len(limits.Items) > 0
	after := podDemand(object, nodeCount)
	before := podDemand(current, nodeCount)
	var out []Finding
	for _, quota := range quotas.Items {
		hard, _ := dig(quota, "status", "hard").(map[string]any)
		used, _ := dig(quota, "status", "used").(map[string]any)
		for resource, limit := range hard {
			key := strings.TrimPrefix(resource, "requests.")
			if _, ok := after[key]; !ok {
				continue
			}
			if after["missing:"+key] > 0 && !defaults {
				out = append(out, finding("WARN_QUOTA_NEEDS_REQUESTS", fmt.Sprintf("项目有 %s 配额，但有容器没写对应的资源预留，Pod 会被拒绝；请填写资源限制或给项目设默认值", resource), fmt.Sprintf("the project has a %s quota but a container sets no value for it; pods will be refused", resource)))
				continue
			}
			add := after[key] - before[key]
			if add <= 0 {
				continue
			}
			have, max := quotaValue(key, fmt.Sprint(used[resource])), quotaValue(key, fmt.Sprint(limit))
			if have+add > max {
				out = append(out, finding("WARN_QUOTA_EXCEEDED", fmt.Sprintf("项目配额 %s 不够：已用 %s，上限 %s，这次需要再加 %s，多出的 Pod 会创建失败", resource, formatQuota(key, have), formatQuota(key, max), formatQuota(key, add)), fmt.Sprintf("project quota %s is short: %s used of %s, this change adds %s", resource, formatQuota(key, have), formatQuota(key, max), formatQuota(key, add))))
			}
		}
	}
	return out
}

// podDemand is what a workload's pods request in total: "cpu" (millicores),
// "memory" (bytes), "limits.cpu", "limits.memory" and "pods"; "missing:<key>"
// counts containers without that value.
func podDemand(object map[string]any, nodeCount int) map[string]int64 {
	out := map[string]int64{}
	if object == nil {
		return out
	}
	specs := podSpecs(object)
	if len(specs) == 0 {
		return out
	}
	pods := int64(1)
	switch str(object, "kind") {
	case "Deployment", "StatefulSet", "ReplicaSet":
		pods = int64(intOf(dig(object, "spec", "replicas"), 1))
	case "DaemonSet":
		pods = int64(max(nodeCount, 1))
	case "Job":
		pods = int64(intOf(dig(object, "spec", "parallelism"), 1))
	}
	out["pods"] = pods
	for _, key := range []string{"cpu", "memory", "limits.cpu", "limits.memory"} {
		out[key] = 0
	}
	for _, entry := range anyList(specs[0]["containers"]) {
		container, _ := entry.(map[string]any)
		for key, path := range map[string][2]string{"cpu": {"requests", "cpu"}, "memory": {"requests", "memory"}, "limits.cpu": {"limits", "cpu"}, "limits.memory": {"limits", "memory"}} {
			value := str(container, "resources", path[0], path[1])
			if value == "" && path[0] == "requests" {
				value = str(container, "resources", "limits", path[1]) // requests default to limits
			}
			if value == "" {
				out["missing:"+key]++
				continue
			}
			out[key] += quotaValue(key, value) * pods
		}
	}
	return out
}

// quotaValue parses a quota amount: CPU in millicores, the rest as bytes or
// counts.
func quotaValue(key, value string) int64 {
	if strings.HasSuffix(key, "cpu") {
		if number, ok := strings.CutSuffix(value, "m"); ok {
			parsed, _ := strconv.ParseInt(number, 10, 64)
			return parsed
		}
		parsed, _ := strconv.ParseFloat(value, 64)
		return int64(parsed * 1000)
	}
	return quantityBytes(value)
}

func formatQuota(key string, value int64) string {
	switch {
	case strings.HasSuffix(key, "cpu"):
		return fmt.Sprintf("%gcore", float64(value)/1000)
	case strings.HasSuffix(key, "memory"):
		return fmt.Sprintf("%dMi", value>>20)
	}
	return strconv.FormatInt(value, 10)
}
