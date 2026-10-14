package aitools

import (
	"strings"
	"testing"

	"github.com/dapenginfo/server-panel-v4/internal/hostexec"
)

func TestEditablePathAndRisk(t *testing.T) {
	for _, value := range []string{"/etc/nginx/nginx.conf", "/etc/php-fpm.d/www.conf", "/etc/ssh/sshd_config", "/opt/app/config.json"} {
		if _, err := editablePath(value); err != nil {
			t.Errorf("%s should be editable: %v", value, err)
		}
	}
	for _, value := range []string{"", "relative/x", "/", "/etc/shadow", "/root/.ssh/authorized_keys", "/etc/ssl/private/site.key", "/proc/sys/vm/swappiness", "/boot/grub2/grub.cfg", "/etc/server-panel/panel.env"} {
		if _, err := editablePath(value); err == nil {
			t.Errorf("%q should be refused", value)
		}
	}
	if editRisk("/etc/ssh/sshd_config") != "L3" || editRisk("/etc/sudoers.d/x") != "L3" || editRisk("/etc/nginx/nginx.conf") != "L2" {
		t.Fatal("risk grading is wrong")
	}
	if name, command := editCheck("auto", "/etc/nginx/conf.d/site.conf"); name != "nginx" || command != "nginx -t" {
		t.Fatalf("nginx check = %s %q", name, command)
	}
	if name, _ := editCheck("auto", "/etc/redis.conf"); name != "none" {
		t.Fatalf("redis has no validator, got %s", name)
	}
}

func TestApplyEditsIsExactAndUnique(t *testing.T) {
	state := hostexec.FileState{Exists: true, Data: []byte("server {\n    listen 80;\n    client_max_body_size 1m;\n}\n")}
	out, err := applyEdits(state, map[string]any{"edits": []any{map[string]any{"old": "client_max_body_size 1m;", "new": "client_max_body_size 100m;"}}})
	if err != nil || !strings.Contains(string(out), "100m") {
		t.Fatalf("edit = %q %v", out, err)
	}
	if _, err := applyEdits(state, map[string]any{"edits": []any{map[string]any{"old": "missing", "new": "x"}}}); err == nil || !strings.Contains(err.Error(), "not found") {
		t.Fatalf("missing text must fail: %v", err)
	}
	twice := hostexec.FileState{Exists: true, Data: []byte("a\na\n")}
	if _, err := applyEdits(twice, map[string]any{"edits": []any{map[string]any{"old": "a", "new": "b"}}}); err == nil || !strings.Contains(err.Error(), "2 times") {
		t.Fatalf("ambiguous text must fail: %v", err)
	}
	if _, err := applyEdits(state, map[string]any{"edits": []any{map[string]any{"old": "password=******", "new": "x"}}}); err == nil {
		t.Fatal("masked secrets must not be edited")
	}
	if out, err := applyEdits(hostexec.FileState{}, map[string]any{"content": ""}); err != nil || len(out) != 0 {
		t.Fatalf("content creates a file: %q %v", out, err)
	}
	if _, err := applyEdits(hostexec.FileState{}, map[string]any{"edits": []any{map[string]any{"old": "a", "new": "b"}}}); err == nil {
		t.Fatal("edits on a missing file must fail")
	}
}

func TestUnifiedDiffAndMasking(t *testing.T) {
	before := "a\nb\nc\nd\ne\nf\ng\nh\n"
	after := "a\nb\nc\nD\ne\nf\ng\nh\ni\n"
	diff, added, removed := unifiedDiff(before, after)
	if added != 2 || removed != 1 || !strings.Contains(diff, "- d") || !strings.Contains(diff, "+ D") || !strings.Contains(diff, "+ i") || !strings.Contains(diff, "@@ 第 2 行 @@") {
		t.Fatalf("diff (+%d -%d):\n%s", added, removed, diff)
	}
	if diff, added, _ := unifiedDiff("", "x\ny\n"); added != 2 || !strings.Contains(diff, "+ x") {
		t.Fatalf("new file diff:\n%s", diff)
	}
	masked := maskSecrets("user=root\npassword = hunter2\nrequirepass s3cret\nAPI_KEY: \"abc\"")
	if strings.Contains(masked, "hunter2") || strings.Contains(masked, "s3cret") || strings.Contains(masked, "abc") || !strings.Contains(masked, "user=root") {
		t.Fatalf("masked = %q", masked)
	}
}
