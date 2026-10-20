package k8s

import (
	"strings"
	"testing"
)

const sampleKubeconfig = `apiVersion: v1
kind: Config
current-context: prod
clusters:
- name: c1
  cluster:
    server: https://10.0.0.5:6443
    certificate-authority-data: Q0E=
contexts:
- name: prod
  context:
    cluster: c1
    user: u1
users:
- name: u1
  user:
    token: abc
`

func TestParseKubeconfig(t *testing.T) {
	config, names, err := ParseKubeconfig(sampleKubeconfig, "")
	if err != nil || config.Server != "https://10.0.0.5:6443" || string(config.CA) != "CA" || config.Token != "abc" || len(names) != 1 {
		t.Fatalf("config=%+v names=%v err=%v", config, names, err)
	}
	refused := map[string]string{
		"exec":          "    exec:\n      command: aws\n",
		"auth-provider": "    auth-provider:\n      name: gcp\n",
		"token file":    "    tokenFile: /etc/passwd\n",
		"basic auth":    "    username: admin\n",
	}
	for name, extra := range refused {
		text := strings.Replace(sampleKubeconfig, "    token: abc\n", extra, 1)
		if _, _, err := ParseKubeconfig(text, ""); err == nil {
			t.Errorf("%s must be refused", name)
		}
	}
	insecure := strings.Replace(sampleKubeconfig, "certificate-authority-data: Q0E=", "insecure-skip-tls-verify: true", 1)
	if _, _, err := ParseKubeconfig(insecure, ""); err == nil {
		t.Error("insecure-skip-tls-verify must be refused")
	}
	if _, _, err := ParseKubeconfig(sampleKubeconfig, "other"); err == nil {
		t.Error("a missing context must be reported")
	}
}

func TestAgentBootstrapScriptAndParse(t *testing.T) {
	script, err := AgentBootstrapScript()
	if err != nil {
		t.Fatal(err)
	}
	if len(script) > 8000 {
		t.Fatalf("script is %d bytes; the host channel takes 8192", len(script))
	}
	for _, line := range strings.Split(script, "\n") {
		if len(line) > 400 || strings.Contains(line, "\t") {
			t.Fatalf("line too long or has a tab: %q", line)
		}
	}
	credentials, err := ParseAgentBootstrap("noise\n@@SERVER https://127.0.0.1:6443\n@@CA Q0E=\n@@TOKEN dG9r\n")
	if err != nil || credentials.Token != "tok" || credentials.Server != "https://127.0.0.1:6443" {
		t.Fatalf("credentials=%+v err=%v", credentials, err)
	}
	if _, err := ParseAgentBootstrap("@@ERROR nocluster\n"); err == nil || !strings.Contains(err.Error(), "K3s") {
		t.Fatalf("err=%v", err)
	}
}
