package k8s

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"net/url"
	"regexp"
	"sort"
	"strconv"
	"strings"

	"github.com/dapenginfo/server-panel-v4/internal/hosts"
)

// In-cluster managed databases (design KB6): deploys and lists panel-managed
// PostgreSQL and MySQL StatefulSets with persistent volumes, credentials
// Secret, headless Service, optional PodDisruptionBudget, and a daily backup
// CronJob.

const (
	clusterDBComponentLabel = "cluster-db"
	defaultPostgresImage    = "postgres:16-alpine"
	defaultMySQLImage       = "mysql:8.4"
)

var clusterDBNameRe = regexp.MustCompile(`^[a-z0-9]([-a-z0-9]{0,40}[a-z0-9])?$`)

type ClusterDBInput struct {
	Namespace      string   `json:"namespace"`
	Name           string   `json:"name"`
	Engine         string   `json:"engine"` // postgres | mysql
	Version        string   `json:"version,omitempty"`
	Database       string   `json:"database,omitempty"`
	Username       string   `json:"username,omitempty"`
	Password       string   `json:"password,omitempty"`
	StorageGiB     int      `json:"storageGiB,omitempty"`
	StorageClass   string   `json:"storageClass,omitempty"`
	Replicas       int      `json:"replicas,omitempty"`
	BackupSchedule string   `json:"backupSchedule,omitempty"` // e.g. "0 3 * * *"
	Digest         string   `json:"digest,omitempty"`
	Confirmed      []string `json:"confirmed,omitempty"`
	TakeOver       bool     `json:"takeOver,omitempty"`
}

type ClusterDBSummary struct {
	Namespace      string `json:"namespace"`
	Name           string `json:"name"`
	Engine         string `json:"engine"`
	Image          string `json:"image"`
	Replicas       int    `json:"replicas"`
	ReadyReplicas  int    `json:"readyReplicas"`
	Storage        string `json:"storage"`
	BackupSchedule string `json:"backupSchedule,omitempty"`
	ServiceHost    string `json:"serviceHost"`
	Port           int    `json:"port"`
}

func randomDBPassword() string {
	buf := make([]byte, 16)
	_, _ = rand.Read(buf)
	return hex.EncodeToString(buf)
}

func normalizeClusterDBInput(in ClusterDBInput) (ClusterDBInput, error) {
	in.Namespace = strings.TrimSpace(in.Namespace)
	in.Name = strings.ToLower(strings.TrimSpace(in.Name))
	in.Engine = strings.ToLower(strings.TrimSpace(in.Engine))
	if in.Namespace == "" {
		in.Namespace = "default"
	}
	if !clusterDBNameRe.MatchString(in.Name) {
		return in, fmt.Errorf("%w: invalid database name %q", ErrInvalid, in.Name)
	}
	if in.Engine != "postgres" && in.Engine != "mysql" {
		return in, fmt.Errorf("%w: unsupported engine %q (use postgres or mysql)", ErrInvalid, in.Engine)
	}
	if in.Database == "" {
		in.Database = "app"
	}
	if in.Username == "" {
		in.Username = "appuser"
	}
	if in.Password == "" {
		in.Password = randomDBPassword()
	}
	if in.StorageGiB <= 0 {
		in.StorageGiB = 10
	}
	if in.StorageGiB > 2000 {
		in.StorageGiB = 2000
	}
	if in.Replicas <= 0 {
		in.Replicas = 1
	}
	if in.Replicas > 5 {
		in.Replicas = 5
	}
	if strings.TrimSpace(in.BackupSchedule) == "" {
		in.BackupSchedule = "0 3 * * *"
	}
	return in, nil
}

func buildClusterDBObjects(in ClusterDBInput) ([]map[string]any, error) {
	in, err := normalizeClusterDBInput(in)
	if err != nil {
		return nil, err
	}

	labels := map[string]any{
		"app.kubernetes.io/name":       in.Name,
		"app.kubernetes.io/managed-by": "server-panel",
		"server-panel.io/component":    clusterDBComponentLabel,
		"server-panel.io/db-engine":    in.Engine,
	}
	secretName := in.Name + "-credentials"
	storageSize := fmt.Sprintf("%dGi", in.StorageGiB)
	pvcSpec := map[string]any{
		"accessModes": []any{"ReadWriteOnce"},
		"resources":   map[string]any{"requests": map[string]any{"storage": storageSize}},
	}
	if sc := strings.TrimSpace(in.StorageClass); sc != "" {
		pvcSpec["storageClassName"] = sc
	}

	var image, mountPath, backupCmd string
	var port int
	var env []any
	var secretData map[string]any
	if in.Engine == "postgres" {
		image = defaultPostgresImage
		if v := strings.TrimSpace(in.Version); v != "" {
			image = "postgres:" + v
		}
		port = 5432
		mountPath = "/var/lib/postgresql/data"
		secretData = map[string]any{
			"POSTGRES_DB":       in.Database,
			"POSTGRES_USER":     in.Username,
			"POSTGRES_PASSWORD": in.Password,
		}
		env = []any{
			map[string]any{"name": "POSTGRES_DB", "valueFrom": map[string]any{"secretKeyRef": map[string]any{"name": secretName, "key": "POSTGRES_DB"}}},
			map[string]any{"name": "POSTGRES_USER", "valueFrom": map[string]any{"secretKeyRef": map[string]any{"name": secretName, "key": "POSTGRES_USER"}}},
			map[string]any{"name": "POSTGRES_PASSWORD", "valueFrom": map[string]any{"secretKeyRef": map[string]any{"name": secretName, "key": "POSTGRES_PASSWORD"}}},
			map[string]any{"name": "PGDATA", "value": "/var/lib/postgresql/data/pgdata"},
		}
		backupCmd = fmt.Sprintf(`PGPASSWORD="$POSTGRES_PASSWORD" pg_dump -h %s -U "$POSTGRES_USER" "$POSTGRES_DB" | gzip > /backups/%s-$(date +%%Y%%m%%d-%%H%%M).sql.gz`, in.Name, in.Name)
	} else {
		image = defaultMySQLImage
		if v := strings.TrimSpace(in.Version); v != "" {
			image = "mysql:" + v
		}
		port = 3306
		mountPath = "/var/lib/mysql"
		secretData = map[string]any{
			"MYSQL_DATABASE":      in.Database,
			"MYSQL_USER":          in.Username,
			"MYSQL_PASSWORD":      in.Password,
			"MYSQL_ROOT_PASSWORD": in.Password,
		}
		env = []any{
			map[string]any{"name": "MYSQL_DATABASE", "valueFrom": map[string]any{"secretKeyRef": map[string]any{"name": secretName, "key": "MYSQL_DATABASE"}}},
			map[string]any{"name": "MYSQL_USER", "valueFrom": map[string]any{"secretKeyRef": map[string]any{"name": secretName, "key": "MYSQL_USER"}}},
			map[string]any{"name": "MYSQL_PASSWORD", "valueFrom": map[string]any{"secretKeyRef": map[string]any{"name": secretName, "key": "MYSQL_PASSWORD"}}},
			map[string]any{"name": "MYSQL_ROOT_PASSWORD", "valueFrom": map[string]any{"secretKeyRef": map[string]any{"name": secretName, "key": "MYSQL_ROOT_PASSWORD"}}},
		}
		backupCmd = fmt.Sprintf(`mysqldump -h %s -u "$MYSQL_USER" -p"$MYSQL_PASSWORD" "$MYSQL_DATABASE" | gzip > /backups/%s-$(date +%%Y%%m%%d-%%H%%M).sql.gz`, in.Name, in.Name)
	}

	objects := []map[string]any{
		{
			"apiVersion": "v1",
			"kind":       "Secret",
			"metadata": map[string]any{
				"name":      secretName,
				"namespace": in.Namespace,
				"labels":    labels,
			},
			"type":       "Opaque",
			"stringData": secretData,
		},
		{
			"apiVersion": "v1",
			"kind":       "Service",
			"metadata": map[string]any{
				"name":      in.Name,
				"namespace": in.Namespace,
				"labels":    labels,
			},
			"spec": map[string]any{
				"clusterIP": "None",
				"selector":  map[string]any{"app.kubernetes.io/name": in.Name},
				"ports":     []any{map[string]any{"name": in.Engine, "port": port, "targetPort": port}},
			},
		},
		{
			"apiVersion": "apps/v1",
			"kind":       "StatefulSet",
			"metadata": map[string]any{
				"name":      in.Name,
				"namespace": in.Namespace,
				"labels":    labels,
				"annotations": map[string]any{
					"server-panel.io/backup-schedule": in.BackupSchedule,
					"server-panel.io/db-storage":      storageSize,
				},
			},
			"spec": map[string]any{
				"serviceName": in.Name,
				"replicas":    in.Replicas,
				"selector":    map[string]any{"matchLabels": map[string]any{"app.kubernetes.io/name": in.Name}},
				"template": map[string]any{
					"metadata": map[string]any{"labels": labels},
					"spec": map[string]any{
						"containers": []any{
							map[string]any{
								"name":         in.Engine,
								"image":        image,
								"ports":        []any{map[string]any{"containerPort": port, "name": in.Engine}},
								"env":          env,
								"volumeMounts": []any{map[string]any{"name": "data", "mountPath": mountPath}},
								"resources": map[string]any{
									"requests": map[string]any{"cpu": "250m", "memory": "256Mi"},
									"limits":   map[string]any{"cpu": "1000m", "memory": "1Gi"},
								},
							},
						},
					},
				},
				"volumeClaimTemplates": []any{
					map[string]any{
						"metadata": map[string]any{"name": "data"},
						"spec":     pvcSpec,
					},
				},
			},
		},
		{
			"apiVersion": "batch/v1",
			"kind":       "CronJob",
			"metadata": map[string]any{
				"name":      in.Name + "-backup",
				"namespace": in.Namespace,
				"labels":    labels,
			},
			"spec": map[string]any{
				"schedule":          in.BackupSchedule,
				"concurrencyPolicy": "Forbid",
				"jobTemplate": map[string]any{
					"spec": map[string]any{
						"template": map[string]any{
							"spec": map[string]any{
								"restartPolicy": "OnFailure",
								"containers": []any{
									map[string]any{
										"name":         "backup",
										"image":        image,
										"command":      []any{"/bin/sh", "-c", backupCmd},
										"env":          env,
										"volumeMounts": []any{map[string]any{"name": "backups", "mountPath": "/backups"}},
									},
								},
								"volumes": []any{
									map[string]any{"name": "backups", "emptyDir": map[string]any{}},
								},
							},
						},
					},
				},
			},
		},
	}

	if in.Replicas > 1 {
		objects = append(objects, map[string]any{
			"apiVersion": "policy/v1",
			"kind":       "PodDisruptionBudget",
			"metadata": map[string]any{
				"name":      in.Name + "-pdb",
				"namespace": in.Namespace,
				"labels":    labels,
			},
			"spec": map[string]any{
				"minAvailable": strconv.Itoa(in.Replicas - 1),
				"selector":     map[string]any{"matchLabels": map[string]any{"app.kubernetes.io/name": in.Name}},
			},
		})
	}
	return objects, nil
}

// ListClusterDatabases returns all panel-managed in-cluster databases.
func (s *Service) ListClusterDatabases(ctx context.Context, user hosts.User, clusterID, namespace string) ([]ClusterDBSummary, error) {
	cluster, err := s.Cluster(ctx, user, clusterID)
	if err != nil {
		return nil, err
	}
	client, err := s.client(ctx, cluster)
	if err != nil {
		return nil, err
	}
	ns := strings.TrimSpace(namespace)
	path := "/apis/apps/v1/statefulsets"
	if ns != "" {
		path = "/apis/apps/v1/namespaces/" + url.PathEscape(ns) + "/statefulsets"
	}
	var list struct {
		Items []map[string]any `json:"items"`
	}
	q := url.Values{"labelSelector": {"server-panel.io/component=" + clusterDBComponentLabel}, "limit": {"200"}}
	if err := client.Do(ctx, Request{Path: path, Query: q, As: s.Identity(ctx, user)}, &list); err != nil {
		return nil, err
	}
	out := []ClusterDBSummary{}
	for _, sts := range list.Items {
		name := stringAt(sts, "metadata", "name")
		itemNS := stringAt(sts, "metadata", "namespace")
		labels := stringMapAt(sts, "metadata", "labels")
		ann := stringMapAt(sts, "metadata", "annotations")
		engine := labels["server-panel.io/db-engine"]
		port := 5432
		if engine == "mysql" {
			port = 3306
		}
		img := ""
		if containers := sliceAt(sts, "spec", "template", "spec", "containers"); len(containers) > 0 {
			if c, ok := containers[0].(map[string]any); ok {
				img, _ = c["image"].(string)
			}
		}
		out = append(out, ClusterDBSummary{
			Namespace:      itemNS,
			Name:           name,
			Engine:         engine,
			Image:          img,
			Replicas:       intAt(sts, "spec", "replicas"),
			ReadyReplicas:  intAt(sts, "status", "readyReplicas"),
			Storage:        ann["server-panel.io/db-storage"],
			BackupSchedule: ann["server-panel.io/backup-schedule"],
			ServiceHost:    fmt.Sprintf("%s.%s.svc.cluster.local", name, itemNS),
			Port:           port,
		})
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Namespace != out[j].Namespace {
			return out[i].Namespace < out[j].Namespace
		}
		return out[i].Name < out[j].Name
	})
	return out, nil
}

// PlanClusterDatabase previews creating or updating an in-cluster database.
func (s *Service) PlanClusterDatabase(ctx context.Context, user hosts.User, clusterID string, in ClusterDBInput) (Plan, []map[string]any, error) {
	objects, err := buildClusterDBObjects(in)
	if err != nil {
		return Plan{}, nil, err
	}
	plan, err := s.Plan(ctx, user, clusterID, objects)
	return plan, objects, err
}

// ApplyClusterDatabase creates or updates an in-cluster database via Plan -> Apply.
func (s *Service) ApplyClusterDatabase(ctx context.Context, user hosts.User, clusterID string, in ClusterDBInput) ([]Result, error) {
	objects, err := buildClusterDBObjects(in)
	if err != nil {
		return nil, err
	}
	return s.Apply(ctx, user, clusterID, ApplyInput{
		Objects:   objects,
		Digest:    in.Digest,
		Confirmed: in.Confirmed,
		TakeOver:  in.TakeOver,
		Action:    "k8s.clusterdb.apply",
	})
}
