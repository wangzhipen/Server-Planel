package sitestage

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"
)

func TestScriptsFitTheHostChannel(t *testing.T) {
	allow := make([]string, 20)
	for i := range allow {
		allow[i] = "2001:db8:aaaa:bbbb:cccc:dddd:eeee:ff0" + string(rune('a'+i%6)) + "/128"
	}
	slug := strings.Repeat("a", 60)
	for name, body := range map[string]string{
		"create": confScript(slug, 8081, allow, true), "configure": confScript(slug, 8081, allow, false),
		"publish": publishScript(slug, true), "refresh": refreshScript(slug), "status": script(slug, statusBody),
		"rollback": script(slug, rollbackBody), "remove": script(slug, removeBody),
	} {
		if packed := pack(body); len(packed) > 5000 {
			t.Errorf("%s: %d bytes", name, len(packed))
		}
		for _, left := range []string{"__SLUG__", "__PORT__", "__CONF__", "__FORCE__"} {
			if strings.Contains(body, left) {
				t.Errorf("%s: %s is left", name, left)
			}
		}
	}
}

func TestRequestsAreChecked(t *testing.T) {
	service := &Service{Exec: func(context.Context, string, string, time.Duration) (string, error) {
		t.Fatal("ran")
		return "", nil
	}}
	for _, request := range []Request{
		{Action: "create", Port: 80}, {Action: "create", Port: 8081, Allow: []string{"1.2.3.4; }"}},
		{Action: "configure", Port: 70000}, {Action: "drop"},
	} {
		if _, err := service.Do(context.Background(), "h", "a.com", request); !errors.Is(err, ErrInvalid) {
			t.Errorf("%+v: %v", request, err)
		}
	}
	for _, domain := range []string{"", "a/b", "../x", "a b", "$(x)"} {
		if _, err := service.Status(context.Background(), "h", domain); !errors.Is(err, ErrInvalid) {
			t.Errorf("%q: %v", domain, err)
		}
	}
}

func TestFailuresAndStatus(t *testing.T) {
	reply := ""
	service := &Service{Exec: func(context.Context, string, string, time.Duration) (string, error) { return reply, nil }}
	reply = "\n__FAILED__ drift\n"
	if _, err := service.Do(context.Background(), "h", "a.com", Request{Action: "publish"}); !errors.Is(err, ErrDrift) {
		t.Fatal(err)
	}
	reply = "broken pipe"
	if _, err := service.Status(context.Background(), "h", "a.com"); err == nil {
		t.Fatal("no answer taken for success")
	}
	reply = "\nROOT /var/www/a.com\nPREVIOUS\nFILES /var/www/.sp-staging/a-com/files\nPORT 8081\nALLOW 1.2.3.4\nCREATED 1764000000\nDRIFT\nCHANGES 2\nDIFF A new file.html\nDIFF D old.html\n__OK__\n"
	status, err := service.Status(context.Background(), "h", "a.com")
	if err != nil || !status.Exists || status.Port != 8081 || len(status.Allow) != 1 || !status.Drift || !status.CanRollback || status.ChangeCount != 2 || status.Changes[0].Path != "new file.html" || status.CreatedAt == "" {
		t.Fatalf("%+v %v", status, err)
	}
}
