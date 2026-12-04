package sitessl

import (
	"errors"
	"os/exec"
	"strings"
	"testing"
)

func TestTuningRendersEachSetting(t *testing.T) {
	tuning, err := normalizeTuning(&Tuning{Gzip: true, CacheDays: 7, UploadMB: 64, RateKB: 512, Hotlink: &Hotlink{Allowed: []string{" *.Example.org ", "partner.com"}, Empty: true}, ErrorPages: map[string]string{"404": "没有这个页面 <b>", "50x": " "}})
	if err != nil {
		t.Fatal(err)
	}
	if len(tuning.ErrorPages) != 1 || len(tuning.Hotlink.Extensions) == 0 || tuning.Hotlink.Allowed[0] != "*.example.org" {
		t.Fatalf("%+v", tuning)
	}
	conf := renderTuning("example-com", tuning)
	for _, want := range []string{"gzip on;", "expires $sp_expires;", "set $sp_expires 7d;", "valid_referers none blocked server_names *.example.org partner.com;", "if ($sp_hotlink = 11) { return 403; }", "client_max_body_size 64m;", "limit_rate 512k;", "error_page 404 /.server-panel-error/404.html;", "alias /etc/nginx/server-panel.d/example-com/errors/;"} {
		if !strings.Contains(conf, want) {
			t.Fatalf("missing %q in\n%s", want, conf)
		}
	}
	if strings.Contains(conf, "50x.html") {
		t.Fatal("an empty error page was kept")
	}
	if page := errorPage("404", "没有这个页面 <b>"); !strings.Contains(page, "&lt;b&gt;") {
		t.Fatal("the text is not escaped")
	}
	back := parseSettings("file tuning " + strings.SplitN(conf, "\n", 2)[0] + "\nphp /run/php/php8.3-fpm.sock\nphpsock /run/php/php8.1-fpm.sock\nphpsock /run/php/php8.3-fpm.sock")
	if back.Tuning == nil || back.Tuning.UploadMB != 64 || back.PHP != "/run/php/php8.3-fpm.sock" || len(back.PHPSockets) != 2 || back.PHPSockets[0].Version != "8.1" {
		t.Fatalf("%+v %+v", back.Tuning, back)
	}
	if empty, err := normalizeTuning(&Tuning{}); empty != nil || err != nil {
		t.Fatal("nothing set must remove the file")
	}
}

func TestTuningRefusesBadInput(t *testing.T) {
	for _, bad := range []Tuning{
		{CacheDays: 400},
		{UploadMB: -1},
		{Hotlink: &Hotlink{Allowed: []string{"a b"}}},
		{Hotlink: &Hotlink{Extensions: []string{"j;pg"}}},
		{ErrorPages: map[string]string{"403": "x"}},
	} {
		if _, err := normalizeTuning(&bad); !errors.Is(err, ErrInvalid) {
			t.Fatalf("%+v accepted", bad)
		}
	}
	if _, _, err := normalizeSettings("example.com", Settings{PHP: "/etc/passwd"}, nil); !errors.Is(err, ErrInvalid) {
		t.Fatal("a socket outside the PHP folders was accepted")
	}
}

func TestTuningScriptIsValidShell(t *testing.T) {
	sh, err := exec.LookPath("sh")
	if err != nil {
		t.Skip("no shell")
	}
	tuning, _ := normalizeTuning(&Tuning{ErrorPages: map[string]string{"404": "it's gone", "50x": "back soon"}})
	settings := Settings{Tuning: tuning}
	script := settingsWriteScript("example-com", renderSettings("example-com", settings), nil, nil, tuning, "/run/php/php8.3-fpm.sock", nil)
	if output, err := exec.Command(sh, "-n", "-c", script).CombinedOutput(); err != nil {
		t.Fatalf("%v: %s", err, output)
	}
	if !strings.Contains(script, `sed -i 's#fastcgi_pass unix:[^;]*;#fastcgi_pass unix:/run/php/php8.3-fpm.sock;#' "$C"`) || !strings.Contains(script, `errors/50x.html`) {
		t.Fatal(script)
	}
}
