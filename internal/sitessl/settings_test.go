package sitessl

import (
	"context"
	"crypto/sha1"
	"encoding/base64"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestSettingsValidationAndRendering(t *testing.T) {
	settings, users, err := normalizeSettings("example.com", Settings{
		Aliases:  []string{"WWW.example.com", "example.com", "www.example.com", ""},
		Redirect: &Redirect{Target: "https://new.example.org/", Code: 307, KeepPath: true},
		Allow:    []string{"10.0.0.0/8", "1.2.3.4", "1.2.3.4"},
		Deny:     []string{"5.6.7.8"},
	}, []AuthUser{{User: "ops", Password: "secret1"}, {User: "ops"}, {User: "old"}})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Join(settings.Aliases, ",") != "www.example.com" || settings.Redirect.Code != 301 || settings.Redirect.Target != "https://new.example.org" || len(settings.Allow) != 2 || len(users) != 2 {
		t.Fatalf("normalized %+v %+v", settings, users)
	}
	files := renderSettings("example-com", settings)
	if !strings.Contains(files["aliases"], "server_name www.example.com;") {
		t.Fatalf("aliases:\n%s", files["aliases"])
	}
	if !strings.Contains(files["redirect"], "return 301 https://new.example.org$request_uri;") || !strings.Contains(files["redirect"], "acme-challenge") {
		t.Fatalf("redirect:\n%s", files["redirect"])
	}
	access := files["access"]
	if strings.Index(access, "deny 5.6.7.8;") > strings.Index(access, "allow 10.0.0.0/8;") || !strings.HasSuffix(strings.Split(access, "auth_basic")[0], "deny all;\n") || !strings.Contains(access, "server-panel-auth/example-com.htpasswd") {
		t.Fatalf("access order:\n%s", access)
	}
	// Round trip through the first-line marks, as read back from the host.
	output := "file aliases " + strings.SplitN(files["aliases"], "\n", 2)[0] + "\nfile redirect " + strings.SplitN(files["redirect"], "\n", 2)[0] + "\nfile access " + strings.SplitN(access, "\n", 2)[0] + "\nuser ops\nuser old\n"
	back := parseSettings(output)
	if strings.Join(back.Aliases, ",") != "www.example.com" || back.Redirect == nil || !back.Redirect.KeepPath || len(back.Allow) != 2 || back.Deny[0] != "5.6.7.8" || strings.Join(back.AuthUsers, ",") != "old,ops" {
		t.Fatalf("parsed %+v", back)
	}

	for _, bad := range []Settings{
		{Aliases: []string{"bad name"}},
		{Redirect: &Redirect{Target: "https://example.com"}},
		{Redirect: &Redirect{Target: "javascript:alert(1)"}},
		{Redirect: &Redirect{Target: "https://x.org/$host"}},
		{Allow: []string{"1.2.3"}},
	} {
		if _, _, err := normalizeSettings("example.com", bad, nil); !errors.Is(err, ErrInvalid) {
			t.Errorf("must refuse %+v", bad)
		}
	}
	if _, _, err := normalizeSettings("example.com", Settings{}, []AuthUser{{User: "a b", Password: "secret1"}}); !errors.Is(err, ErrInvalid) {
		t.Error("bad user name")
	}
	if _, _, err := normalizeSettings("example.com", Settings{}, []AuthUser{{User: "a", Password: "123"}}); !errors.Is(err, ErrInvalid) {
		t.Error("short password")
	}
}

func TestSSHAMatchesNginxScheme(t *testing.T) {
	hash := ssha("secret1")
	raw, err := base64.StdEncoding.DecodeString(strings.TrimPrefix(hash, "{SSHA}"))
	if err != nil || len(raw) != sha1.Size+8 {
		t.Fatalf("hash %q", hash)
	}
	sum := sha1.Sum(append([]byte("secret1"), raw[sha1.Size:]...))
	if string(sum[:]) != string(raw[:sha1.Size]) {
		t.Fatal("digest mismatch")
	}
}

func TestSettingsScriptsParseAndSave(t *testing.T) {
	settings, users, _ := normalizeSettings("example.com", Settings{Aliases: []string{"www.example.com"}, Allow: []string{"1.2.3.4"}}, []AuthUser{{User: "ops", Password: "it's$ecret"}, {User: "kept"}})
	script := settingsWriteScript("example-com", renderSettings("example-com", settings), users, nil, nil, "", nil)
	if shell, err := exec.LookPath("sh"); err == nil {
		for name, body := range map[string]string{"write": script, "read": settingsReadScript("example-com")} {
			file := filepath.Join(t.TempDir(), name+".sh")
			_ = os.WriteFile(file, []byte(body), 0o600)
			if out, err := exec.Command(shell, "-n", file).CombinedOutput(); err != nil {
				t.Fatalf("%s does not parse: %v %s", name, err, out)
			}
		}
	}
	if strings.Contains(script, "it's$ecret") || !strings.Contains(script, "grep -m 1 '^kept:'") {
		t.Fatal("passwords must be hashed and kept users copied")
	}

	s := newTestService(t)
	host := &fakeHost{}
	s.Runner = host.runner(t)
	// A new user without a password is refused before anything is written.
	if _, err := s.SaveSiteSettings(context.Background(), "h1", "example.com", Settings{}, []AuthUser{{User: "fresh"}}); !errors.Is(err, ErrInvalid) {
		t.Fatalf("new user without password: %v", err)
	}
}
