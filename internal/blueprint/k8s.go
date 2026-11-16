package blueprint

import (
	"crypto/rand"
	"fmt"
	"math/big"
	"regexp"
	"sort"
	"strconv"
	"strings"
)

// K8s blueprints (design KA3): the same recipe idea on a cluster. Every
// step becomes an object of one pipeline plan, so the person confirms once
// on the usual change card (diff, policy, conflicts) and the pipeline
// writes everything as them. The delivery sheet adds the access address,
// the project, where the logs are and how to roll back.

// K8sEnv is what a K8s blueprint needs from outside the package.
type K8sEnv struct {
	ClusterID string
	// Convert turns a market Compose app into objects (k8s.ConvertApp).
	Convert func(app, namespace string, mirror bool) (objects []map[string]any, notes []Text, problems []Text)
	// Issuer is the cluster's certificate issuer ("" when there is none).
	Issuer string
}

// K8sBlueprint is a cluster recipe.
type K8sBlueprint struct {
	ID          string
	Version     string
	Name        Text
	Description Text
	Params      []Param
	// Objects builds the objects (in apply order) and the notes to read
	// before confirming.
	Objects func(v Values, env K8sEnv) ([]map[string]any, []Text, error)
	Sheet   func(v Values, env K8sEnv) []SheetLine
}

// K8sSummary is a K8s blueprint in a list.
type K8sSummary struct {
	ID          string  `json:"id"`
	Version     string  `json:"version"`
	Name        Text    `json:"name"`
	Description Text    `json:"description"`
	Params      []Param `json:"params"`
}

// K8sPlan is what the confirmation card shows besides the pipeline plan.
type K8sPlan struct {
	Blueprint string           `json:"blueprint"`
	Version   string           `json:"version"`
	Values    Values           `json:"values"`
	Objects   []map[string]any `json:"objects"`
	Steps     []Text           `json:"steps"`
	Notes     []Text           `json:"notes"`
	Sheet     []SheetLine      `json:"sheet"`
}

var (
	imagePattern    = regexp.MustCompile(`^[a-z0-9]([-a-z0-9._/:@]*[A-Za-z0-9])?$`)
	schedulePattern = regexp.MustCompile(`^(@(hourly|daily|weekly|monthly|yearly)|([0-9*/,-]+ ){4}[0-9*/,A-Za-z-]+)$`)
	sizePattern     = regexp.MustCompile(`^[1-9][0-9]{0,3}Gi$`)
)

// Resolve fills defaults and validates, with the K8s parameter types:
// image, count (1–10), schedule (cron) and size ("10Gi").
func (b K8sBlueprint) Resolve(input Values) (Values, error) {
	plain := Blueprint{Params: make([]Param, len(b.Params))}
	special := map[string]string{}
	for index, param := range b.Params {
		plain.Params[index] = param
		switch param.Type {
		case "image", "count", "schedule", "size", "command":
			special[param.Name] = param.Type
			plain.Params[index].Type = "text"
		}
	}
	values, err := plain.Resolve(input)
	problems := []Text{}
	var invalid InvalidError
	if err != nil {
		if typed, ok := err.(InvalidError); ok {
			invalid = typed
			problems = append(problems, invalid.Problems...)
		} else {
			return values, err
		}
	}
	for _, param := range b.Params {
		value := values[param.Name]
		if value == "" {
			continue
		}
		ok := true
		switch special[param.Name] {
		case "image":
			ok = len(value) <= 300 && imagePattern.MatchString(value) && !strings.Contains(value, "..")
		case "count":
			count, err := strconv.Atoi(value)
			ok = err == nil && count >= 1 && count <= 10
		case "schedule":
			ok = schedulePattern.MatchString(value)
		case "size":
			ok = sizePattern.MatchString(value)
		case "command":
			ok = len(value) <= 300 && !strings.ContainsAny(value, "\n\r\x00")
		}
		if param.Type == "app" && ok {
			ok = len(value) <= 40
		}
		if !ok {
			problems = append(problems, T(param.Ask.Zh+"不对："+value, param.Ask.En+" is not valid: "+value))
		}
	}
	if len(problems) > 0 {
		return values, InvalidError{Problems: problems}
	}
	return values, nil
}

// Plan resolves the values and lays out the objects; the caller runs them
// through the pipeline's dry run.
func (b K8sBlueprint) Plan(input Values, env K8sEnv) (K8sPlan, error) {
	values, err := b.Resolve(input)
	if err != nil {
		return K8sPlan{}, err
	}
	objects, notes, err := b.Objects(values, env)
	if err != nil {
		return K8sPlan{}, err
	}
	plan := K8sPlan{Blueprint: b.ID, Version: b.Version, Values: values, Objects: objects, Steps: []Text{}, Notes: notes, Sheet: b.Sheet(values, env)}
	if plan.Notes == nil {
		plan.Notes = []Text{}
	}
	for _, object := range objects {
		plan.Steps = append(plan.Steps, objectStep(object))
	}
	return plan, nil
}

// Identities are "Kind namespace/name" of the objects, sorted: an apply
// must carry exactly the objects the blueprint makes.
func Identities(objects []map[string]any) []string {
	out := []string{}
	for _, object := range objects {
		out = append(out, identity(object))
	}
	sort.Strings(out)
	return out
}

func identity(object map[string]any) string {
	kind, _ := object["kind"].(string)
	metadata, _ := object["metadata"].(map[string]any)
	namespace, _ := metadata["namespace"].(string)
	name, _ := metadata["name"].(string)
	return kind + " " + namespace + "/" + name
}

func objectStep(object map[string]any) Text {
	kind, _ := object["kind"].(string)
	metadata, _ := object["metadata"].(map[string]any)
	name, _ := metadata["name"].(string)
	zh := map[string]string{
		"Namespace": "项目", "Deployment": "无状态负载", "StatefulSet": "有状态负载", "Service": "服务", "Ingress": "域名入口",
		"Secret": "密钥", "ConfigMap": "配置", "CronJob": "定时任务", "PersistentVolumeClaim": "存储申请",
	}[kind]
	if zh == "" {
		zh = kind
	}
	return T("创建或更新"+zh+" "+name, "Create or update "+kind+" "+name)
}

// Summary lists a blueprint.
func (b K8sBlueprint) Summary() K8sSummary {
	return K8sSummary{ID: b.ID, Version: b.Version, Name: b.Name, Description: b.Description, Params: b.Params}
}

// Lint is the static check: both languages, a version, objects and sheet.
func (b K8sBlueprint) Lint() error {
	if b.ID == "" || b.Version == "" || b.Name.Zh == "" || b.Name.En == "" || b.Objects == nil || b.Sheet == nil {
		return fmt.Errorf("%s: incomplete", b.ID)
	}
	for _, param := range b.Params {
		if param.Ask.Zh == "" || param.Ask.En == "" {
			return fmt.Errorf("%s: parameter %q has no question", b.ID, param.Name)
		}
	}
	return nil
}

// ---- object helpers ---------------------------------------------------------

func labels(v Values, blueprint, component string) map[string]any {
	return map[string]any{"app": component, "app.kubernetes.io/name": component, "app.kubernetes.io/part-of": v["name"], "server-panel.io/blueprint": blueprint}
}

func objectMeta(name, namespace string, labels map[string]any) map[string]any {
	return map[string]any{"name": name, "namespace": namespace, "labels": labels}
}

func namespaceObject(v Values, blueprint string) map[string]any {
	return map[string]any{"apiVersion": "v1", "kind": "Namespace", "metadata": map[string]any{"name": v["namespace"], "labels": map[string]any{"server-panel.io/blueprint": blueprint}}}
}

var sizes = map[string][4]string{
	"s": {"100m", "500m", "128Mi", "256Mi"},
	"m": {"250m", "1", "256Mi", "1Gi"},
	"l": {"500m", "2", "1Gi", "4Gi"},
}

func resources(size string) map[string]any {
	preset, ok := sizes[size]
	if !ok {
		preset = sizes["s"]
	}
	return map[string]any{"requests": map[string]any{"cpu": preset[0], "memory": preset[2]}, "limits": map[string]any{"cpu": preset[1], "memory": preset[3]}}
}

func atoi(value string, fallback int) int {
	if number, err := strconv.Atoi(value); err == nil {
		return number
	}
	return fallback
}

func webDeployment(v Values, blueprint string, env []any) map[string]any {
	port := atoi(v["port"], 80)
	container := map[string]any{
		"name": v["name"], "image": v["image"],
		"ports":     []any{map[string]any{"name": "http", "containerPort": port}},
		"resources": resources(v["size"]),
		// TCP probes work for any web app; an HTTP path is the app's own.
		"readinessProbe": map[string]any{"tcpSocket": map[string]any{"port": port}, "initialDelaySeconds": 5, "periodSeconds": 10},
		"livenessProbe":  map[string]any{"tcpSocket": map[string]any{"port": port}, "initialDelaySeconds": 30, "periodSeconds": 20},
	}
	if len(env) > 0 {
		container["env"] = env
	}
	return map[string]any{
		"apiVersion": "apps/v1", "kind": "Deployment",
		"metadata": objectMeta(v["name"], v["namespace"], labels(v, blueprint, v["name"])),
		"spec": map[string]any{
			"replicas": atoi(v["replicas"], 1),
			"selector": map[string]any{"matchLabels": map[string]any{"app": v["name"]}},
			"template": map[string]any{
				"metadata": map[string]any{"labels": labels(v, blueprint, v["name"])},
				"spec":     map[string]any{"containers": []any{container}},
			},
		},
	}
}

func webService(v Values, blueprint string) map[string]any {
	port := atoi(v["port"], 80)
	return map[string]any{
		"apiVersion": "v1", "kind": "Service",
		"metadata": objectMeta(v["name"], v["namespace"], labels(v, blueprint, v["name"])),
		"spec": map[string]any{
			"selector": map[string]any{"app": v["name"]},
			"ports":    []any{map[string]any{"name": "http", "port": port, "targetPort": port}},
		},
	}
}

// webIngress publishes the service on the domain; with an issuer it asks
// for a certificate too.
func webIngress(v Values, blueprint, service string, port int, issuer string) map[string]any {
	metadata := objectMeta(v["name"], v["namespace"], labels(v, blueprint, v["name"]))
	spec := map[string]any{
		"rules": []any{map[string]any{"host": v["domain"], "http": map[string]any{"paths": []any{map[string]any{
			"path": "/", "pathType": "Prefix",
			"backend": map[string]any{"service": map[string]any{"name": service, "port": map[string]any{"number": port}}},
		}}}}},
	}
	if issuer != "" && v["https"] != "no" {
		metadata["annotations"] = map[string]any{"cert-manager.io/cluster-issuer": issuer}
		spec["tls"] = []any{map[string]any{"hosts": []any{v["domain"]}, "secretName": v["name"] + "-tls"}}
	}
	return map[string]any{"apiVersion": "networking.k8s.io/v1", "kind": "Ingress", "metadata": metadata, "spec": spec}
}

func randomPassword() string {
	const alphabet = "ABCDEFGHJKLMNPQRSTUVWXYZabcdefghijkmnopqrstuvwxyz23456789"
	out := make([]byte, 24)
	for index := range out {
		n, _ := rand.Int(rand.Reader, big.NewInt(int64(len(alphabet))))
		out[index] = alphabet[n.Int64()]
	}
	return string(out)
}

func hub(v Values) string {
	if v["mirror"] == "no" {
		return ""
	}
	return "docker.m.daocloud.io/"
}

// ---- delivery sheet ----------------------------------------------------------

func clusterLink(env K8sEnv, rest string) string {
	return "/k8s/" + env.ClusterID + rest
}

func accessLines(v Values, env K8sEnv, service string, port int) []SheetLine {
	inside := fmt.Sprintf("http://%s.%s.svc:%d", service, v["namespace"], port)
	if v["domain"] == "" {
		return []SheetLine{
			{Label: T("访问地址", "Address"), Value: "集群内 " + inside + "（未设域名：在“网络”里发布到域名）", ValueEn: "Inside the cluster " + inside + " (no domain: publish it under Network)"},
		}
	}
	scheme := "http://"
	if env.Issuer != "" && v["https"] != "no" {
		scheme = "https://"
	}
	address := scheme + v["domain"] + "/"
	return []SheetLine{
		{Label: T("访问地址", "Address"), Value: address, Link: address},
		{Label: T("集群内地址", "Inside the cluster"), Value: inside},
	}
}

func projectLines(v Values, env K8sEnv, kind, name string) []SheetLine {
	return []SheetLine{
		{Label: T("项目", "Project"), Value: v["namespace"], Link: clusterLink(env, "/workloads?namespace="+v["namespace"])},
		{Label: T("日志入口", "Logs"), Value: kind + " " + v["namespace"] + "/" + name + " → 日志", ValueEn: kind + " " + v["namespace"] + "/" + name + " → Logs", Link: clusterLink(env, "/workloads/"+strings.ToLower(kind)+"s?namespace="+v["namespace"]+"&name="+name)},
	}
}

func rollbackLine(v Values, kind string) SheetLine {
	return SheetLine{Label: T("回滚方法", "Roll back"), Value: "负载详情 → 历史版本 → 回滚到上一版；整体撤销：删除项目 " + v["namespace"], ValueEn: kind + " details → History → Roll back; to undo everything, delete the project " + v["namespace"]}
}

// ---- the four -----------------------------------------------------------------

func nameParam() Param {
	return Param{Name: "name", Type: "app", Required: true, Ask: T("应用名（小写字母、数字、连字符）", "the app name (lowercase letters, digits, hyphens)")}
}
func namespaceParam() Param {
	return Param{Name: "namespace", Type: "app", Required: true, Default: "{name}", Ask: T("项目（命名空间）", "the project (namespace)")}
}
func imageParam() Param {
	return Param{Name: "image", Type: "image", Required: true, Ask: T("镜像（可用“从代码构建”产出的镜像）", "the image (a build's image works)")}
}
func optionalDomain() Param {
	return Param{Name: "domain", Type: "domain", Ask: T("域名（可选）", "the domain (optional)")}
}
func httpsParam() Param {
	return Param{Name: "https", Type: "enum", Default: "yes", Options: []string{"yes", "no"}, Ask: T("申请 HTTPS 证书（yes / no）", "issue an HTTPS certificate (yes / no)")}
}
func sizeParam() Param {
	return Param{Name: "size", Type: "enum", Default: "s", Options: []string{"s", "m", "l"}, Ask: T("资源规格（s / m / l）", "the size (s / m / l)")}
}
func mirrorParam() Param {
	return Param{Name: "mirror", Type: "enum", Default: "yes", Options: []string{"yes", "no"}, Ask: T("经镜像源拉取官方镜像（yes / no）", "pull official images through the mirror (yes / no)")}
}

var databases = map[string]struct {
	image, data string
	port        int
	env         func(secret string) []any
	clientEnv   map[string]string
}{
	"postgres": {image: "library/postgres:16-alpine", data: "/var/lib/postgresql/data", port: 5432,
		env: func(secret string) []any {
			return []any{
				map[string]any{"name": "POSTGRES_DB", "valueFrom": secretKey(secret, "database")},
				map[string]any{"name": "POSTGRES_USER", "valueFrom": secretKey(secret, "username")},
				map[string]any{"name": "POSTGRES_PASSWORD", "valueFrom": secretKey(secret, "password")},
				map[string]any{"name": "PGDATA", "value": "/var/lib/postgresql/data/pgdata"},
			}
		}},
	"mysql": {image: "library/mysql:8.4", data: "/var/lib/mysql", port: 3306,
		env: func(secret string) []any {
			return []any{
				map[string]any{"name": "MYSQL_DATABASE", "valueFrom": secretKey(secret, "database")},
				map[string]any{"name": "MYSQL_USER", "valueFrom": secretKey(secret, "username")},
				map[string]any{"name": "MYSQL_PASSWORD", "valueFrom": secretKey(secret, "password")},
				map[string]any{"name": "MYSQL_ROOT_PASSWORD", "valueFrom": secretKey(secret, "rootPassword")},
			}
		}},
}

func secretKey(secret, key string) map[string]any {
	return map[string]any{"secretKeyRef": map[string]any{"name": secret, "key": key}}
}

func databaseObjects(v Values, blueprint string) []map[string]any {
	engine := databases[v["database"]]
	name := v["name"] + "-db"
	secret := map[string]any{
		"apiVersion": "v1", "kind": "Secret", "type": "Opaque",
		"metadata": objectMeta(name, v["namespace"], labels(v, blueprint, name)),
		"stringData": map[string]any{
			"database": strings.ReplaceAll(v["name"], "-", "_"), "username": "app",
			"password": randomPassword(), "rootPassword": randomPassword(),
		},
	}
	set := map[string]any{
		"apiVersion": "apps/v1", "kind": "StatefulSet",
		"metadata": objectMeta(name, v["namespace"], labels(v, blueprint, name)),
		"spec": map[string]any{
			"serviceName": name, "replicas": 1,
			"selector": map[string]any{"matchLabels": map[string]any{"app": name}},
			"template": map[string]any{
				"metadata": map[string]any{"labels": labels(v, blueprint, name)},
				"spec": map[string]any{"containers": []any{map[string]any{
					"name": "db", "image": hub(v) + engine.image,
					"env":            engine.env(name),
					"ports":          []any{map[string]any{"name": "db", "containerPort": engine.port}},
					"volumeMounts":   []any{map[string]any{"name": "data", "mountPath": engine.data}},
					"resources":      resources("m"),
					"readinessProbe": map[string]any{"tcpSocket": map[string]any{"port": engine.port}, "initialDelaySeconds": 10, "periodSeconds": 10},
				}}},
			},
			"volumeClaimTemplates": []any{map[string]any{
				"metadata": map[string]any{"name": "data"},
				"spec":     map[string]any{"accessModes": []any{"ReadWriteOnce"}, "resources": map[string]any{"requests": map[string]any{"storage": v["dbsize"]}}},
			}},
		},
	}
	service := map[string]any{
		"apiVersion": "v1", "kind": "Service",
		"metadata": objectMeta(name, v["namespace"], labels(v, blueprint, name)),
		"spec":     map[string]any{"selector": map[string]any{"app": name}, "ports": []any{map[string]any{"name": "db", "port": engine.port, "targetPort": engine.port}}},
	}
	return []map[string]any{secret, set, service}
}

func appDatabaseEnv(v Values) []any {
	engine := databases[v["database"]]
	name := v["name"] + "-db"
	ref := func(key string) map[string]any {
		return map[string]any{"secretKeyRef": map[string]any{"name": name, "key": key}}
	}
	return []any{
		map[string]any{"name": "DB_HOST", "value": name},
		map[string]any{"name": "DB_PORT", "value": strconv.Itoa(engine.port)},
		map[string]any{"name": "DB_NAME", "valueFrom": ref("database")},
		map[string]any{"name": "DB_USER", "valueFrom": ref("username")},
		map[string]any{"name": "DB_PASSWORD", "valueFrom": ref("password")},
	}
}

func k8sBuiltins() []K8sBlueprint {
	webParams := []Param{nameParam(), namespaceParam(), imageParam(),
		{Name: "port", Type: "port", Required: true, Default: "80", Ask: T("容器端口", "the container port")},
		{Name: "replicas", Type: "count", Default: "2", Ask: T("副本数（1–10）", "replicas (1–10)")},
		sizeParam(), optionalDomain(), httpsParam()}
	webObjects := func(id string, extra func(v Values) ([]map[string]any, []any)) func(Values, K8sEnv) ([]map[string]any, []Text, error) {
		return func(v Values, env K8sEnv) ([]map[string]any, []Text, error) {
			objects := []map[string]any{namespaceObject(v, id)}
			var env2 []any
			if extra != nil {
				more, envs := extra(v)
				objects, env2 = append(objects, more...), envs
			}
			objects = append(objects, webDeployment(v, id, env2), webService(v, id))
			notes := []Text{}
			if v["domain"] != "" {
				objects = append(objects, webIngress(v, id, v["name"], atoi(v["port"], 80), env.Issuer))
				if env.Issuer == "" && v["https"] != "no" {
					notes = append(notes, T("集群没有证书签发方：域名先以 HTTP 上线，装好 cert-manager 后再申请证书", "The cluster has no certificate issuer: the domain goes live on HTTP; issue the certificate after installing cert-manager"))
				}
				notes = append(notes, T("把域名解析到集群入口（或经面板 Nginx 发布）后才能访问", "Point the domain at the cluster's ingress (or publish it through the panel's Nginx) to reach it"))
			}
			if atoi(v["replicas"], 1) == 1 {
				notes = append(notes, T("单副本：更新或节点故障时会短暂中断", "One replica: updates and node failures interrupt it briefly"))
			}
			return objects, notes, nil
		}
	}
	webSheet := func(v Values, env K8sEnv) []SheetLine {
		return join(accessLines(v, env, v["name"], atoi(v["port"], 80)), projectLines(v, env, "Deployment", v["name"]), []SheetLine{rollbackLine(v, "Deployment")})
	}
	return []K8sBlueprint{
		{
			ID: "k8s-web-app", Version: "1", Name: T("Web 应用", "Web app"),
			Description: T("项目 → 无状态负载（探针、资源限制）→ 服务 →（可选）域名入口与证书", "Project → Deployment (probes, limits) → Service → (optional) domain and certificate"),
			Params:      webParams,
			Objects:     webObjects("k8s-web-app", nil),
			Sheet:       webSheet,
		},
		{
			ID: "k8s-web-db", Version: "1", Name: T("带数据库的 Web 应用", "Web app with a database"),
			Description: T("项目 → 数据库口令密钥 → 数据库（有状态负载 + 数据卷）→ Web 应用（自动注入连接信息）→ 服务 → 域名入口", "Project → database secret → database (StatefulSet + volume) → web app (connection injected) → Service → domain"),
			Params: append(append([]Param{}, webParams...),
				Param{Name: "database", Type: "enum", Default: "postgres", Options: []string{"postgres", "mysql"}, Ask: T("数据库（postgres / mysql）", "the database (postgres / mysql)")},
				Param{Name: "dbsize", Type: "size", Default: "5Gi", Ask: T("数据库存储大小（如 5Gi）", "the database volume size (like 5Gi)")},
				mirrorParam()),
			Objects: webObjects("k8s-web-db", func(v Values) ([]map[string]any, []any) {
				return databaseObjects(v, "k8s-web-db"), appDatabaseEnv(v)
			}),
			Sheet: func(v Values, env K8sEnv) []SheetLine {
				db := v["name"] + "-db"
				return join(webSheet(v, env), []SheetLine{
					{Label: T("数据库", "Database"), Value: v["database"] + " · " + db + "." + v["namespace"] + ".svc:" + strconv.Itoa(databases[v["database"]].port)},
					{Label: T("口令在哪里", "Where the password is"), Value: "Secret " + v["namespace"] + "/" + db + "（应用已通过 DB_HOST / DB_USER / DB_PASSWORD 等环境变量读取）", Link: clusterLink(env, "/config/secrets?namespace="+v["namespace"]+"&name="+db)},
					{Label: T("数据", "Data"), Value: "数据卷 data-" + db + "-0（" + v["dbsize"] + "）；删除项目会一并删除数据"},
				})
			},
		},
		{
			ID: "k8s-cronjob", Version: "1", Name: T("定时任务", "Scheduled job"),
			Description: T("项目 → 定时任务（北京时间、不重叠、保留最近记录）", "Project → CronJob (China time, no overlap, recent runs kept)"),
			Params: []Param{nameParam(), namespaceParam(), imageParam(),
				{Name: "schedule", Type: "schedule", Required: true, Default: "0 3 * * *", Ask: T("执行时间（cron，按北京时间）", "the schedule (cron, China time)")},
				{Name: "command", Type: "command", Ask: T("命令（可选，空则用镜像默认）", "the command (optional; the image's default when empty)")},
				sizeParam()},
			Objects: func(v Values, _ K8sEnv) ([]map[string]any, []Text, error) {
				container := map[string]any{"name": v["name"], "image": v["image"], "resources": resources(v["size"])}
				if command := strings.TrimSpace(v["command"]); command != "" {
					container["command"] = []any{"sh", "-c", command}
				}
				job := map[string]any{
					"apiVersion": "batch/v1", "kind": "CronJob",
					"metadata": objectMeta(v["name"], v["namespace"], labels(v, "k8s-cronjob", v["name"])),
					"spec": map[string]any{
						"schedule": v["schedule"], "timeZone": "Asia/Shanghai",
						"concurrencyPolicy": "Forbid", "successfulJobsHistoryLimit": 3, "failedJobsHistoryLimit": 3,
						"jobTemplate": map[string]any{"spec": map[string]any{
							"backoffLimit": 1,
							"template": map[string]any{
								"metadata": map[string]any{"labels": labels(v, "k8s-cronjob", v["name"])},
								"spec":     map[string]any{"restartPolicy": "Never", "containers": []any{container}},
							},
						}},
					},
				}
				return []map[string]any{namespaceObject(v, "k8s-cronjob"), job}, []Text{T("时区按北京时间（需要 Kubernetes 1.27 以上）", "Runs on China time (needs Kubernetes 1.27 or later)")}, nil
			},
			Sheet: func(v Values, env K8sEnv) []SheetLine {
				return join([]SheetLine{{Label: T("执行时间", "Schedule"), Value: v["schedule"] + "（Asia/Shanghai）"}}, projectLines(v, env, "CronJob", v["name"]),
					[]SheetLine{{Label: T("回滚方法", "Roll back"), Value: "定时任务详情 → 暂停；或改回原镜像；整体撤销：删除项目 " + v["namespace"], ValueEn: "CronJob details → Suspend, or set the old image back; to undo everything, delete the project " + v["namespace"]}})
			},
		},
		{
			ID: "k8s-compose", Version: "1", Name: T("Compose 上集群", "Compose to the cluster"),
			Description: T("市场 Compose 应用 → 转换为项目、负载、服务、数据卷与密钥 →（可选）域名入口", "Market Compose app → project, workloads, services, volumes and secrets → (optional) domain"),
			Params: []Param{
				{Name: "app", Type: "app", Required: true, Ask: T("市场应用", "the market app")},
				{Name: "name", Type: "app", Required: true, Default: "{app}", Ask: T("应用名", "the app name")},
				{Name: "namespace", Type: "app", Required: true, Default: "{app}", Ask: T("项目（命名空间）", "the project (namespace)")},
				{Name: "service", Type: "app", Ask: T("对外的服务名（设域名时必填）", "the service to publish (with a domain)")},
				{Name: "port", Type: "port", Ask: T("对外服务的端口（设域名时必填）", "that service's port (with a domain)")},
				optionalDomain(), httpsParam(), mirrorParam(),
			},
			Objects: func(v Values, env K8sEnv) ([]map[string]any, []Text, error) {
				if env.Convert == nil {
					return nil, nil, InvalidError{Problems: []Text{T("转换不可用", "Conversion is unavailable")}}
				}
				objects, notes, problems := env.Convert(v["app"], v["namespace"], v["mirror"] != "no")
				if len(problems) > 0 {
					return nil, nil, InvalidError{Problems: problems}
				}
				if v["domain"] != "" {
					if v["service"] == "" || v["port"] == "" {
						return nil, nil, InvalidError{Problems: []Text{T("设了域名就要指定对外的服务名和端口", "With a domain, name the service and port to publish")}}
					}
					found := false
					for _, object := range objects {
						if identity(object) == "Service "+v["namespace"]+"/"+v["service"] {
							found = true
						}
					}
					if !found {
						return nil, nil, InvalidError{Problems: []Text{T("转换结果里没有服务 "+v["service"], "The converted app has no service "+v["service"])}}
					}
					objects = append(objects, webIngress(v, "k8s-compose", v["service"], atoi(v["port"], 80), env.Issuer))
				}
				return objects, notes, nil
			},
			Sheet: func(v Values, env K8sEnv) []SheetLine {
				lines := []SheetLine{}
				if v["service"] != "" {
					lines = accessLines(v, env, v["service"], atoi(v["port"], 80))
				} else {
					lines = append(lines, SheetLine{Label: T("访问地址", "Address"), Value: "未设域名：在“网络”里把服务发布到域名或节点端口", ValueEn: "No domain: publish a service under Network, on a domain or a node port"})
				}
				return join(lines,
					[]SheetLine{{Label: T("项目", "Project"), Value: v["namespace"], Link: clusterLink(env, "/workloads?namespace="+v["namespace"])},
						{Label: T("日志入口", "Logs"), Value: "负载 → 选中负载 → 日志", ValueEn: "Workloads → a workload → Logs", Link: clusterLink(env, "/workloads?namespace="+v["namespace"])},
						{Label: T("口令在哪里", "Where the passwords are"), Value: "项目 " + v["namespace"] + " 的密钥（Secret）", ValueEn: "The Secrets of the project " + v["namespace"], Link: clusterLink(env, "/config/secrets?namespace="+v["namespace"])},
						rollbackLine(v, "Deployment")})
			},
		},
	}
}

// K8sCatalog holds the K8s blueprints.
type K8sCatalog struct{ items []K8sBlueprint }

// K8sBuiltin is the catalog of the four K8s blueprints.
func K8sBuiltin() *K8sCatalog { return &K8sCatalog{items: k8sBuiltins()} }

func (c *K8sCatalog) Get(id string) (K8sBlueprint, error) {
	for _, item := range c.items {
		if item.ID == strings.TrimSpace(id) {
			return item, nil
		}
	}
	return K8sBlueprint{}, ErrNotFound
}

func (c *K8sCatalog) All() []K8sBlueprint { return append([]K8sBlueprint{}, c.items...) }

func (c *K8sCatalog) List() []K8sSummary {
	out := []K8sSummary{}
	for _, item := range c.items {
		out = append(out, item.Summary())
	}
	return out
}
