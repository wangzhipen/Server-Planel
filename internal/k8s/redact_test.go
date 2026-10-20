package k8s

import (
	"encoding/json"
	"strings"
	"testing"
)

func decode(t *testing.T, text string) map[string]any {
	t.Helper()
	var out map[string]any
	if err := json.Unmarshal([]byte(text), &out); err != nil {
		t.Fatal(err)
	}
	return out
}

func TestRedactNeverLeaksSecretValues(t *testing.T) {
	cases := []string{
		`{"kind":"Secret","metadata":{"name":"db","annotations":{"kubectl.kubernetes.io/last-applied-configuration":"{\"data\":{\"password\":\"czNjcjN0\"}}"},"managedFields":[{"manager":"kubectl"}]},"data":{"password":"czNjcjN0"},"stringData":{"user":"s3cr3t"}}`,
		`{"kind":"ConfigMap","metadata":{"name":"app"},"data":{"DB_PASSWORD":"s3cr3t","tls.key":"s3cr3t","mode":"prod"}}`,
		`{"kind":"Deployment","metadata":{"name":"web"},"spec":{"template":{"spec":{"containers":[{"name":"db","env":[{"name":"MYSQL_ROOT_PASSWORD","value":"s3cr3t"},{"name":"PORT","value":"3306"},{"name":"API_TOKEN","valueFrom":{"secretKeyRef":{"name":"x","key":"y"}}}],"args":["--db-password=s3cr3t","--port=80"]}]}}}}`,
		`{"kind":"CronJob","metadata":{"name":"c"},"spec":{"jobTemplate":{"spec":{"template":{"spec":{"initContainers":[{"name":"i","env":[{"name":"SECRET_KEY","value":"s3cr3t"}]}],"containers":[]}}}}}}`,
	}
	for _, text := range cases {
		original := decode(t, text)
		redacted := Redact(original)
		data, _ := json.Marshal(redacted)
		if strings.Contains(string(data), "s3cr3t") || strings.Contains(string(data), "czNjcjN0") {
			t.Errorf("leaked: %s", data)
		}
		if strings.Contains(string(data), "managedFields") {
			t.Errorf("managedFields kept: %s", data)
		}
		// The input is not modified.
		before, _ := json.Marshal(original)
		if !strings.Contains(string(before), "s3cr3t") && !strings.Contains(string(before), "czNjcjN0") {
			t.Errorf("input was modified: %s", before)
		}
	}
	cm := Redact(decode(t, cases[1]))
	if cm["data"].(map[string]any)["mode"] != "prod" {
		t.Error("plain ConfigMap values must stay readable")
	}
	deploy, _ := json.Marshal(Redact(decode(t, cases[2])))
	for _, keep := range []string{`"3306"`, `--port=80`, `secretKeyRef`} {
		if !strings.Contains(string(deploy), keep) {
			t.Errorf("%s was removed: %s", keep, deploy)
		}
	}
}

func TestToYAMLOrder(t *testing.T) {
	text := ToYAML(map[string]any{"status": map[string]any{"phase": "Running"}, "spec": map[string]any{"containers": []any{map[string]any{"name": "a"}}}, "kind": "Pod", "apiVersion": "v1", "metadata": map[string]any{"name": "p"}})
	if !strings.HasPrefix(text, "apiVersion: v1\nkind: Pod\nmetadata:") || strings.Index(text, "spec:") > strings.Index(text, "status:") {
		t.Fatalf("yaml:\n%s", text)
	}
	t.Log("\n" + text)
}
