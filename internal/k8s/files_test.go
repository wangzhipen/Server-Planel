package k8s

import (
	"context"
	"errors"
	"testing"

	"github.com/dapenginfo/server-panel-v4/internal/hosts"
)

func TestParseStatSortsDirectoriesFirst(t *testing.T) {
	out := parseStat([]byte("regular file|12|1700000000|-rw-r--r--|b.txt\ndirectory|4096|1700000000|drwxr-xr-x|Zeta\nsymbolic link|7|1700000000|lrwxrwxrwx|link\nregular empty file|0|1|-rw-r--r--|a|b\nbroken line\n"))
	if len(out) != 4 {
		t.Fatalf("entries = %+v", out)
	}
	if out[0].Name != "Zeta" || out[0].Type != "dir" {
		t.Fatalf("directory not first: %+v", out[0])
	}
	if out[1].Name != "a|b" || out[1].Type != "file" || out[1].Size != 0 {
		t.Fatalf("pipe in name: %+v", out[1])
	}
	if out[3].Name != "link" || out[3].Type != "link" {
		t.Fatalf("link: %+v", out[3])
	}
}

func TestFileAccessGuards(t *testing.T) {
	service, _, _ := newTestService(t)
	ctx := context.Background()
	target := FileTarget{Namespace: "shop", Pod: "web-1", Path: "/data"}
	if _, err := service.ListFiles(ctx, hosts.User{ID: "u-ro", Role: RoleReadOnly}, "c1", target); !errors.Is(err, ErrDenied) {
		t.Fatalf("read-only user: %v", err)
	}
	if _, err := service.ListFiles(ctx, hosts.User{ID: "u-admin", Role: RoleAdmin}, "c1", FileTarget{Namespace: "shop", Pod: "web-1", Path: "data"}); !errors.Is(err, ErrInvalid) {
		t.Fatalf("relative path: %v", err)
	}
	if err := service.DeleteFile(ctx, hosts.User{ID: "u-admin", Role: RoleAdmin}, "c1", FileTarget{Namespace: "shop", Pod: "web-1", Path: "/etc/../usr"}); !errors.Is(err, ErrDenied) {
		t.Fatalf("protected path: %v", err)
	}
	if err := service.UploadFile(ctx, hosts.User{ID: "u-admin", Role: RoleAdmin}, "c1", target, MaxUpload+1, nil); !errors.Is(err, ErrInvalid) {
		t.Fatalf("oversized upload: %v", err)
	}
}
