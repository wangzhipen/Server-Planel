package k8s

import (
	"crypto/rand"
	"fmt"
	"math/big"
	"regexp"
	"sort"
	"strconv"
	"strings"

	"github.com/dapenginfo/server-panel-v4/internal/market"
	"github.com/goccy/go-yaml"
)

// Converting a market Docker app (a Compose project) to Kubernetes objects
// (step 7). Each app gets its own namespace by default and keeps its
// Compose service names as Service names, so "db:3306" keeps working.
// Generated passwords go into one Secret; data directories become claims;
// depends_on becomes an init container that waits for the dependency.

// Note is a bilingual remark about a conversion.
type Note struct {
	Zh string `json:"zh"`
	En string `json:"en"`
}

// ConvertResult is a converted app, ready for review as YAML.
type ConvertResult struct {
	App       string `json:"app"`
	Name      string `json:"name"`
	Namespace string `json:"namespace"`
	YAML      string `json:"yaml,omitempty"`
	// Problems make the app unconvertible; Notes are things to know.
	Problems []Note `json:"problems"`
	Notes    []Note `json:"notes"`
	objects  []map[string]any
}

// knownPorts are the ports of common images that Compose files reach by
// service name without declaring them.
var knownPorts = map[string][]int{
	"mysql": {3306}, "mariadb": {3306}, "postgres": {5432}, "redis": {6379}, "mongo": {27017}, "memcached": {11211},
	"rabbitmq": {5672, 15672}, "elasticsearch": {9200, 9300}, "clickhouse-server": {8123, 9000}, "nats": {4222},
}

var placeholder = regexp.MustCompile(`\$\{(SP_[A-Z0-9_]+)(:-[^}]*)?\}`)

const dataMarker = "__SP_DATA__"

func secretMarker(name string) string { return "__SP_SECRET_" + name + "__" }

var secretMarkers = regexp.MustCompile(`__SP_SECRET_([A-Z0-9_]+)__`)

func randomSecret(length int) string {
	const alphabet = "ABCDEFGHJKLMNPQRSTUVWXYZabcdefghijkmnopqrstuvwxyz23456789"
	out := make([]byte, length)
	for index := range out {
		n, _ := rand.Int(rand.Reader, big.NewInt(int64(len(alphabet))))
		out[index] = alphabet[n.Int64()]
	}
	return string(out)
}

var kubeName = regexp.MustCompile(`[^a-z0-9-]+`)

func dnsName(text string) string {
	name := strings.Trim(kubeName.ReplaceAllString(strings.ToLower(text), "-"), "-")
	if len(name) > 50 {
		name = strings.TrimRight(name[:50], "-")
	}
	if name == "" {
		name = "x"
	}
	return name
}

// ConvertApp converts a market Docker app. Secrets are generated with
// secret (random when nil).
func ConvertApp(app market.ComposeApp, namespace string, mirror bool, secret func(string) string) ConvertResult {
	if secret == nil {
		secret = func(string) string { return randomSecret(20) }
	}
	result := ConvertResult{App: app.ID, Name: app.Name, Namespace: namespace, Problems: []Note{}, Notes: []Note{}}
	if namespace == "" {
		result.Namespace = dnsName(app.ID)
	}
	problem := func(zh, en string) { result.Problems = append(result.Problems, Note{zh, en}) }
	note := func(zh, en string) { result.Notes = append(result.Notes, Note{zh, en}) }
	if app.HostSetup {
		note("这个应用安装时会调整主机参数（如 vm.max_map_count），请先在集群节点上设置好。", "The app adjusts host settings on install (such as vm.max_map_count); set them on the cluster nodes first.")
	}
	secrets := map[string]string{}
	text := placeholder.ReplaceAllStringFunc(app.YAML, func(match string) string {
		name := placeholder.FindStringSubmatch(match)[1]
		switch {
		case name == "SP_HUB":
			if mirror {
				return "docker.m.daocloud.io/"
			}
			return ""
		case name == "SP_GHCR":
			if mirror {
				return "ghcr.m.daocloud.io/"
			}
			return "ghcr.io/"
		case name == "SP_TZ":
			return "Asia/Shanghai"
		case name == "SP_DATA":
			return dataMarker
		case strings.HasPrefix(name, "SP_PORT"):
			index, _ := strconv.Atoi(strings.TrimPrefix(name, "SP_PORT"))
			if index >= 1 && index <= len(app.Ports) {
				return strconv.Itoa(app.Ports[index-1].Default)
			}
			return "0"
		case strings.HasPrefix(name, "SP_PW") || name == "SP_TOKEN":
			key := strings.ToLower(strings.TrimPrefix(name, "SP_"))
			if _, ok := secrets[key]; !ok {
				length := 20
				if name == "SP_TOKEN" {
					length = 44
				}
				secrets[key] = secret(key)
				if len(secrets[key]) == 0 {
					secrets[key] = randomSecret(length)
				}
			}
			return secretMarker(strings.ToUpper(key))
		}
		return match
	})
	var compose struct {
		Services map[string]map[string]any `yaml:"services"`
	}
	if err := yaml.Unmarshal([]byte(text), &compose); err != nil || len(compose.Services) == 0 {
		problem("Compose 文件无法解析。", "The Compose file cannot be read.")
		return result
	}
	names := make([]string, 0, len(compose.Services))
	for name := range compose.Services {
		names = append(names, name)
	}
	sort.Strings(names)
	instance := dnsName(app.ID)
	secretName := instance + "-secrets"
	// Ports first: dependencies wait on them.
	ports := map[string][]int{}
	webPorts := map[int]bool{}
	for _, port := range app.Ports {
		if port.Web {
			webPorts[port.Default] = true
		}
	}
	published := map[string][]int{} // service -> host ports
	for _, name := range names {
		service := compose.Services[name]
		for _, entry := range anyList(service["ports"]) {
			host, container, ok := parsePort(fmt.Sprint(entry))
			if ok {
				ports[name] = appendUnique(ports[name], container)
				if host > 0 {
					published[name] = append(published[name], host)
				}
			}
		}
		for _, entry := range anyList(service["expose"]) {
			if port, err := strconv.Atoi(strings.Split(fmt.Sprint(entry), "/")[0]); err == nil {
				ports[name] = appendUnique(ports[name], port)
			}
		}
		if len(ports[name]) == 0 {
			image := str(service, "image")
			base := image[strings.LastIndex(image, "/")+1:]
			base, _, _ = strings.Cut(base, ":")
			ports[name] = knownPorts[base]
		}
	}
	var objects []map[string]any
	labels := func(service string) map[string]any {
		return map[string]any{"app.kubernetes.io/name": service, "app.kubernetes.io/instance": instance, "app.kubernetes.io/part-of": instance}
	}
	envFromSecret := func(variable, key string) map[string]any {
		return map[string]any{"name": variable, "valueFrom": map[string]any{"secretKeyRef": map[string]any{"name": secretName, "key": key}}}
	}
	usedSecret := false
	for _, name := range names {
		service := compose.Services[name]
		workload := dnsName(name)
		image := str(service, "image")
		if image == "" {
			problem(fmt.Sprintf("服务 %s 需要在本地构建镜像（build），无法直接部署。", name), fmt.Sprintf("Service %s builds its image locally and cannot be deployed as is.", name))
			continue
		}
		if mode := str(service, "network_mode"); mode == "host" || str(service, "pid") == "host" {
			problem(fmt.Sprintf("服务 %s 使用主机网络或主机进程空间。", name), fmt.Sprintf("Service %s uses the host network or PID namespace.", name))
		}
		for _, entry := range anyList(service["extra_hosts"]) {
			if strings.Contains(fmt.Sprint(entry), "host-gateway") {
				problem(fmt.Sprintf("服务 %s 需要访问宿主机（host-gateway），在集群里没有对应的地址。", name), fmt.Sprintf("Service %s reaches the Docker host (host-gateway), which has no equivalent in a cluster.", name))
			}
		}
		container := map[string]any{"name": workload, "image": image}
		var env []any
		extraEnv := map[string]bool{}
		addEnv := func(variable string, value string) {
			markers := secretMarkers.FindAllStringSubmatch(value, -1)
			switch {
			case len(markers) == 0:
				env = append(env, map[string]any{"name": variable, "value": value})
			case len(markers) == 1 && value == markers[0][0]:
				env = append(env, envFromSecret(variable, strings.ToLower(markers[0][1])))
			default:
				key := "env-" + dnsName(name) + "-" + dnsName(variable)
				secrets[key] = secretMarkers.ReplaceAllStringFunc(value, func(match string) string {
					return secrets[strings.ToLower(secretMarkers.FindStringSubmatch(match)[1])]
				})
				env = append(env, envFromSecret(variable, key))
			}
			if len(markers) > 0 {
				usedSecret = true
			}
		}
		switch environment := service["environment"].(type) {
		case map[string]any:
			keys := make([]string, 0, len(environment))
			for key := range environment {
				keys = append(keys, key)
			}
			sort.Strings(keys)
			for _, key := range keys {
				value := ""
				if environment[key] != nil {
					value = fmt.Sprint(environment[key])
				}
				addEnv(key, value)
			}
		case []any:
			for _, entry := range environment {
				key, value, _ := strings.Cut(fmt.Sprint(entry), "=")
				addEnv(key, value)
			}
		}
		// Secrets inside command lines become $(VAR) references.
		argv := func(value any) []any {
			var parts []any
			switch typed := value.(type) {
			case []any:
				parts = typed
			case string:
				for _, field := range strings.Fields(typed) {
					parts = append(parts, field)
				}
			}
			for index, part := range parts {
				text := fmt.Sprint(part)
				text = secretMarkers.ReplaceAllStringFunc(text, func(match string) string {
					key := secretMarkers.FindStringSubmatch(match)[1]
					variable := "SP_" + key
					if !extraEnv[variable] {
						extraEnv[variable] = true
						env = append(env, envFromSecret(variable, strings.ToLower(key)))
						usedSecret = true
					}
					return "$(" + variable + ")"
				})
				parts[index] = text
			}
			return parts
		}
		if command := service["command"]; command != nil {
			container["args"] = argv(command)
		}
		if entrypoint := service["entrypoint"]; entrypoint != nil {
			container["command"] = argv(entrypoint)
		}
		if len(env) > 0 {
			container["env"] = env
		}
		var containerPorts []any
		for _, port := range ports[name] {
			containerPorts = append(containerPorts, map[string]any{"containerPort": port, "name": fmt.Sprintf("p-%d", port)})
		}
		if len(containerPorts) > 0 {
			container["ports"] = containerPorts
		}
		if user := str(service, "user"); user != "" {
			uid, gid, _ := strings.Cut(user, ":")
			context := map[string]any{}
			if value, err := strconv.Atoi(uid); err == nil {
				context["runAsUser"] = value
			}
			if value, err := strconv.Atoi(gid); err == nil {
				context["runAsGroup"] = value
			}
			if len(context) > 0 {
				container["securityContext"] = context
			} else {
				note(fmt.Sprintf("服务 %s 的运行用户 %s 不是数字，已忽略。", name, user), fmt.Sprintf("Service %s's user %s is not numeric and was dropped.", name, user))
			}
		}
		if privileged, _ := service["privileged"].(bool); privileged {
			container["securityContext"] = map[string]any{"privileged": true}
		}
		if add := anyList(service["cap_add"]); len(add) > 0 {
			context, _ := container["securityContext"].(map[string]any)
			if context == nil {
				context = map[string]any{}
				container["securityContext"] = context
			}
			context["capabilities"] = map[string]any{"add": add}
		}
		if probe := healthProbe(service["healthcheck"]); probe != nil {
			container["readinessProbe"] = probe
		}
		if service["ulimits"] != nil || service["sysctls"] != nil {
			note(fmt.Sprintf("服务 %s 的 ulimits/sysctls 在集群里使用节点默认值。", name), fmt.Sprintf("Service %s's ulimits/sysctls use the node defaults in the cluster.", name))
		}
		var volumes, mounts, initContainers []any
		for index, entry := range anyList(service["volumes"]) {
			source, target, readOnly := parseVolume(entry)
			switch {
			case source == "/etc/localtime" || source == "/etc/timezone":
				continue // the TZ variable covers it
			case strings.Contains(source, "docker.sock"):
				problem(fmt.Sprintf("服务 %s 需要挂载 Docker 套接字（docker.sock），集群里没有 Docker。", name), fmt.Sprintf("Service %s mounts the Docker socket, which a cluster does not have.", name))
				continue
			case strings.HasPrefix(source, "/"):
				problem(fmt.Sprintf("服务 %s 依赖主机目录 %s。", name, source), fmt.Sprintf("Service %s depends on the host path %s.", name, source))
				continue
			case target == "":
				continue
			}
			sub := strings.TrimPrefix(strings.TrimPrefix(source, dataMarker), "/")
			claim := dnsName(instance + "-" + name + "-" + nonEmpty(sub, strconv.Itoa(index)))
			volume := "data-" + strconv.Itoa(index)
			volumes = append(volumes, map[string]any{"name": volume, "persistentVolumeClaim": map[string]any{"claimName": claim}})
			mount := map[string]any{"name": volume, "mountPath": target}
			if readOnly {
				mount["readOnly"] = true
			}
			mounts = append(mounts, mount)
			size := 5
			if app.DiskMB > 5<<10 {
				size = (app.DiskMB + 1023) >> 10
			}
			objects = append(objects, map[string]any{
				"apiVersion": "v1", "kind": "PersistentVolumeClaim",
				"metadata": map[string]any{"name": claim, "namespace": result.Namespace, "labels": labels(name)},
				"spec":     map[string]any{"accessModes": []any{"ReadWriteOnce"}, "resources": map[string]any{"requests": map[string]any{"storage": fmt.Sprintf("%dGi", size)}}},
			})
			if owner := app.Owners[strings.Split(sub, "/")[0]]; owner != "" && regexp.MustCompile(`^[0-9]+:[0-9]+$`).MatchString(owner) {
				initContainers = append(initContainers, map[string]any{
					"name": "owner-" + strconv.Itoa(index), "image": mirrorHub(mirror) + "library/busybox:1.36",
					"command":      []any{"sh", "-c", "chown -R " + owner + " /target"},
					"volumeMounts": []any{map[string]any{"name": volume, "mountPath": "/target"}},
				})
			}
		}
		if shm := str(service, "shm_size"); shm != "" {
			volumes = append(volumes, map[string]any{"name": "shm", "emptyDir": map[string]any{"medium": "Memory", "sizeLimit": strings.ToUpper(strings.TrimSuffix(strings.ToLower(shm), "b")) + "i"}})
			mounts = append(mounts, map[string]any{"name": "shm", "mountPath": "/dev/shm"})
		}
		if len(mounts) > 0 {
			container["volumeMounts"] = mounts
		}
		// depends_on: wait until each dependency answers on its port.
		var dependencies []string
		switch typed := service["depends_on"].(type) {
		case []any:
			for _, entry := range typed {
				dependencies = append(dependencies, fmt.Sprint(entry))
			}
		case map[string]any:
			for key := range typed {
				dependencies = append(dependencies, key)
			}
		}
		sort.Strings(dependencies)
		for _, dependency := range dependencies {
			if len(ports[dependency]) == 0 {
				problem(fmt.Sprintf("无法确定服务 %s 依赖的 %s 使用的端口。", name, dependency), fmt.Sprintf("The port of %s, which %s depends on, is unknown.", dependency, name))
				continue
			}
			initContainers = append(initContainers, map[string]any{
				"name": "wait-" + dnsName(dependency), "image": mirrorHub(mirror) + "library/busybox:1.36",
				"command": []any{"sh", "-c", fmt.Sprintf("until nc -z -w 2 %s %d; do echo waiting for %s; sleep 2; done", dnsName(dependency), ports[dependency][0], dependency)},
			})
		}
		podSpec := map[string]any{"containers": []any{container}}
		if len(volumes) > 0 {
			podSpec["volumes"] = volumes
		}
		if len(initContainers) > 0 {
			podSpec["initContainers"] = initContainers
		}
		deployment := map[string]any{
			"apiVersion": "apps/v1", "kind": "Deployment",
			"metadata": map[string]any{"name": workload, "namespace": result.Namespace, "labels": labels(name)},
			"spec": map[string]any{
				"replicas": 1,
				"selector": map[string]any{"matchLabels": map[string]any{"app.kubernetes.io/name": name, "app.kubernetes.io/instance": instance}},
				"template": map[string]any{"metadata": map[string]any{"labels": labels(name)}, "spec": podSpec},
			},
		}
		if len(volumes) > 0 {
			// One pod at a time: the claims are single-node.
			deployment["spec"].(map[string]any)["strategy"] = map[string]any{"type": "Recreate"}
		}
		objects = append(objects, deployment)
		if len(ports[name]) > 0 {
			var servicePorts []any
			for _, port := range ports[name] {
				servicePorts = append(servicePorts, map[string]any{"name": fmt.Sprintf("p-%d", port), "port": port, "targetPort": port})
			}
			objects = append(objects, map[string]any{
				"apiVersion": "v1", "kind": "Service",
				"metadata": map[string]any{"name": workload, "namespace": result.Namespace, "labels": labels(name)},
				"spec":     map[string]any{"selector": map[string]any{"app.kubernetes.io/name": name, "app.kubernetes.io/instance": instance}, "ports": servicePorts},
			})
		}
		for _, host := range published[name] {
			if webPorts[host] {
				note(fmt.Sprintf("网页入口是服务 %s：在“网络 → 总览与发布”里用域名发布，或把它改为节点端口。", workload), fmt.Sprintf("The web entry is service %s: publish it by domain under Network, or expose it as a node port.", workload))
			}
		}
	}
	head := []map[string]any{{"apiVersion": "v1", "kind": "Namespace", "metadata": map[string]any{"name": result.Namespace, "labels": map[string]any{"app.kubernetes.io/part-of": instance}}}}
	if len(secrets) > 0 && usedSecret {
		data := map[string]any{}
		for key, value := range secrets {
			data[key] = value
		}
		head = append(head, map[string]any{
			"apiVersion": "v1", "kind": "Secret", "type": "Opaque",
			"metadata":   map[string]any{"name": secretName, "namespace": result.Namespace, "labels": map[string]any{"app.kubernetes.io/instance": instance}},
			"stringData": data,
		})
		note(fmt.Sprintf("自动生成的密码保存在密钥 %s 里（管理员可在“配置 → 密钥”中查看）。", secretName), fmt.Sprintf("Generated passwords are kept in the secret %s (administrators can reveal them under Config → Secrets).", secretName))
	}
	result.objects = append(head, objects...)
	var parts []string
	for _, object := range result.objects {
		parts = append(parts, ToYAML(object))
	}
	result.YAML = strings.Join(parts, "---\n")
	return result
}

func mirrorHub(mirror bool) string {
	if mirror {
		return "docker.m.daocloud.io/"
	}
	return ""
}

func appendUnique(list []int, value int) []int {
	for _, item := range list {
		if item == value {
			return list
		}
	}
	return append(list, value)
}

// parsePort reads "8080:80", "80", "127.0.0.1:8080:80/tcp" or a long entry.
func parsePort(text string) (int, int, bool) {
	text, _, _ = strings.Cut(strings.Trim(text, `"' `), "/")
	parts := strings.Split(text, ":")
	container, err := strconv.Atoi(parts[len(parts)-1])
	if err != nil || container <= 0 {
		return 0, 0, false
	}
	host := 0
	if len(parts) >= 2 {
		host, _ = strconv.Atoi(parts[len(parts)-2])
	}
	return host, container, true
}

// parseVolume reads "src:dst[:ro]" or a long volume entry.
func parseVolume(entry any) (string, string, bool) {
	if long, ok := entry.(map[string]any); ok {
		readOnly, _ := long["read_only"].(bool)
		return str(long, "source"), str(long, "target"), readOnly
	}
	parts := strings.Split(fmt.Sprint(entry), ":")
	switch len(parts) {
	case 1:
		return "", parts[0], false
	case 2:
		return parts[0], parts[1], false
	default:
		return parts[0], parts[1], strings.Contains(parts[2], "ro")
	}
}

// healthProbe turns a Compose healthcheck into a readiness probe.
func healthProbe(value any) map[string]any {
	check, ok := value.(map[string]any)
	if !ok {
		return nil
	}
	if disabled, _ := check["disable"].(bool); disabled {
		return nil
	}
	var command []any
	switch test := check["test"].(type) {
	case string:
		command = []any{"sh", "-c", test}
	case []any:
		if len(test) == 0 {
			return nil
		}
		switch fmt.Sprint(test[0]) {
		case "CMD":
			command = test[1:]
		case "CMD-SHELL":
			if len(test) > 1 {
				command = []any{"sh", "-c", fmt.Sprint(test[1])}
			}
		default:
			return nil
		}
	}
	if len(command) == 0 {
		return nil
	}
	return map[string]any{"exec": map[string]any{"command": command}, "periodSeconds": 10, "failureThreshold": 6}
}

// CompatibleApp is one market Docker app with its conversion verdict.
type CompatibleApp struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	Problems []Note `json:"problems"`
}

// ConvertibleApps lists the market's Docker apps and what stops each one
// from running in a cluster (the compatibility list).
func ConvertibleApps() []CompatibleApp {
	var out []CompatibleApp
	for _, app := range market.ComposeApps() {
		result := ConvertApp(app, "", true, func(string) string { return "x" })
		out = append(out, CompatibleApp{ID: app.ID, Name: app.Name, Problems: result.Problems})
	}
	return out
}

// Objects are the converted objects (K8s blueprints apply them through the
// pipeline).
func (r ConvertResult) Objects() []map[string]any { return r.objects }
