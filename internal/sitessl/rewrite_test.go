package sitessl

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestRewriteTemplatesSkipFilesAndChallenges(t *testing.T) {
	settings, _, err := normalizeSettings("example.com", Settings{Rewrite: &Rewrite{Template: "thinkphp", Custom: "rewrite ^/api/(.*)$ /index.php?s=api/$1 last;\nif ($http_user_agent ~* bot) { return 403; }\n# note\nif ($arg_debug) {\n  return 404;\n}"}}, nil)
	if err != nil {
		t.Fatal(err)
	}
	file := renderSettings("example-com", settings)["rewrite"]
	for _, want := range []string{"if (-e $request_filename) { set $sp_rewrite \"\"; }", "^/\\.well-known/", "if ($sp_rewrite) { rewrite ^(.*)$ /index.php?s=$1 last; }", "rewrite ^/api/(.*)$"} {
		if !strings.Contains(file, want) {
			t.Fatalf("missing %q in\n%s", want, file)
		}
	}
	// The template comes before the custom lines, after the mark line.
	body := strings.SplitN(file, "\n", 2)[1]
	if strings.Index(body, "$sp_rewrite") > strings.Index(body, "^/api/") {
		t.Fatalf("order:\n%s", file)
	}
	back := parseSettings("file rewrite " + strings.SplitN(file, "\n", 2)[0] + "\n")
	if back.Rewrite == nil || back.Rewrite.Template != "thinkphp" || !strings.Contains(back.Rewrite.Custom, "$arg_debug") {
		t.Fatalf("parsed %+v", back.Rewrite)
	}
	// Nothing chosen and nothing typed removes the file.
	settings, _, _ = normalizeSettings("example.com", Settings{Rewrite: &Rewrite{Template: "custom", Custom: "  "}}, nil)
	if settings.Rewrite != nil || renderSettings("example-com", settings)["rewrite"] != "" {
		t.Fatalf("empty rewrite kept: %+v", settings.Rewrite)
	}
}

func TestCustomRewriteRefusesOtherDirectives(t *testing.T) {
	for _, custom := range []string{
		"root /;",
		"location / { alias /etc/; }",
		"include /etc/passwd;",
		"if ($x) { proxy_pass http://evil; }",
		"rewrite ^ /x last",
		"if ($a) {\nif ($b) {\nreturn 403;\n}\n}",
		"if ($a) {\nreturn 403;",
		"}",
		"return 301 https://x.org/'a';",
		"set $x `id`;",
		"rewrite ^/(.*)$ /../../$1 last;",
	} {
		if _, err := normalizeRewrite(&Rewrite{Template: "custom", Custom: custom}, false); !errors.Is(err, ErrInvalid) {
			t.Errorf("must refuse %q: %v", custom, err)
		}
	}
	if _, err := normalizeRewrite(&Rewrite{Template: "joomla"}, false); !errors.Is(err, ErrInvalid) {
		t.Error("unknown template")
	}
	if _, err := normalizeRewrite(&Rewrite{Template: "wordpress"}, true); !errors.Is(err, ErrInvalid) {
		t.Error("template on a proxy site")
	}
	if rewrite, err := normalizeRewrite(&Rewrite{Template: "custom", Custom: "return 403;"}, true); err != nil || rewrite == nil {
		t.Errorf("custom rules on a proxy site: %v", err)
	}
}

func TestPathRedirects(t *testing.T) {
	rules, err := normalizePaths([]PathRedirect{
		{From: "/old.html", To: "/new.html"},
		{From: "/blog/", To: "https://blog.example.org/", Code: 302, Prefix: true},
		{From: " ", To: ""},
	})
	if err != nil || len(rules) != 2 || rules[0].Code != 301 {
		t.Fatalf("%+v %v", rules, err)
	}
	file := renderPaths(rules)
	if !strings.Contains(file, "rewrite ^/old\\.html$ /new.html permanent;") || !strings.Contains(file, "rewrite ^/blog/(.*)$ https://blog.example.org/$1 redirect;") {
		t.Fatalf("paths:\n%s", file)
	}
	back := parseSettings("file paths " + strings.SplitN(file, "\n", 2)[0] + "\n")
	if len(back.Paths) != 2 || !back.Paths[1].Prefix {
		t.Fatalf("parsed %+v", back.Paths)
	}
	for _, bad := range [][]PathRedirect{
		{{From: "old", To: "/new"}},
		{{From: "/a b", To: "/new"}},
		{{From: "/a", To: "/a"}},
		{{From: "/a/", To: "/a/b/", Prefix: true}},
		{{From: "/a/", To: "/b?x=1", Prefix: true}},
		{{From: "/a", To: "javascript:alert(1)"}},
		{{From: "/a", To: "/b;return"}},
		{{From: "/.well-known/acme-challenge/x", To: "/b"}},
		{{From: "/a", To: "/b"}, {From: "/a", To: "/c"}},
	} {
		if _, err := normalizePaths(bad); !errors.Is(err, ErrInvalid) {
			t.Errorf("must refuse %+v", bad)
		}
	}
	many := make([]PathRedirect, maxPathRedirects+1)
	for i := range many {
		many[i] = PathRedirect{From: "/p" + strings.Repeat("x", i+1), To: "/q"}
	}
	if _, err := normalizePaths(many); !errors.Is(err, ErrInvalid) {
		t.Error("too many rules")
	}
}

// The largest settings a user can save still fit one host command, and the
// write script with the new files parses.
func TestRewriteSettingsFitOneCommand(t *testing.T) {
	paths := make([]PathRedirect, maxPathRedirects)
	for i := range paths {
		paths[i] = PathRedirect{From: fmt.Sprintf("/archive/%d/old-article-%x.html", 2000+i, i*7919), To: fmt.Sprintf("/posts/%d/new-article-%x/", 2000+i, i*104729)}
	}
	var custom strings.Builder
	for i := 0; custom.Len() < maxCustomRewrite-60; i++ {
		fmt.Fprintf(&custom, "rewrite ^/r%x/(.*)$ /q%x/$1 last;\n", i*7919, i*31)
	}
	settings, _, err := normalizeSettings("example.com", Settings{Paths: paths, Rewrite: &Rewrite{Template: "wordpress", Custom: custom.String()}, Aliases: []string{"www.example.com"}, Allow: []string{"10.0.0.0/8"}}, nil)
	if err != nil {
		t.Fatal(err)
	}
	script := settingsWriteScript("example-com", renderSettings("example-com", settings), nil, nil, nil, "", nil)
	command := asRoot(script)
	if len(command) > maxSettingsScript || !strings.Contains(command, "gzip -dc") {
		t.Fatalf("full settings take %d characters", len(command))
	}
	// The compressed command unpacks to the script itself on a real shell.
	shell, err := exec.LookPath("sh")
	if err != nil {
		t.Skip("no POSIX shell")
	}
	if _, err := exec.LookPath("gzip"); err != nil {
		t.Skip("no gzip")
	}
	unpack := strings.Replace(strings.TrimSuffix(command, " | $S sh"), `S=""; [ "$(id -u)" = 0 ] || S="sudo -n"; `, "", 1)
	out, err := exec.Command(shell, "-c", unpack).Output()
	if err != nil || string(out) != script {
		t.Fatalf("unpacked %d of %d bytes: %v", len(out), len(script), err)
	}
	file := filepath.Join(t.TempDir(), "write.sh")
	_ = os.WriteFile(file, []byte(script), 0o600)
	if out, err := exec.Command(shell, "-n", file).CombinedOutput(); err != nil {
		t.Fatalf("write script does not parse: %v %s", err, out)
	}
	// A short script is left uncompressed.
	if strings.Contains(asRoot("echo hi"), "gzip") {
		t.Fatal("short script compressed")
	}
}
