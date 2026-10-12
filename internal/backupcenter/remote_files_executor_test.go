package backupcenter

import (
	"errors"
	"testing"
)

func TestRemoteFilesPathStaysInsideAllowedRoots(t *testing.T) {
	executor := &RemoteFilesExecutor{Roots: map[string][]string{"web": {"/var/www", "/opt/apps/"}, "*": {"/srv"}}}
	cases := []struct {
		host, path, want string
		ok               bool
	}{
		{"web", "/var/www/site", "/var/www/site", true},
		{"web", "/var/www", "/var/www", true},
		{"web", "/opt/apps/a//b/", "/opt/apps/a/b", true},
		{"web", "/var/wwwx", "", false},
		{"web", "/var/www/../etc", "", false},
		{"web", "relative/path", "", false},
		{"web", "/srv/data", "", false}, // exact host entry wins over "*"
		{"other", "/srv/data", "/srv/data", true},
		{"other", "/etc", "", false},
	}
	for _, item := range cases {
		got, err := executor.remotePath(Source{Kind: SourceFiles, HostID: item.host, Path: item.path})
		if item.ok && (err != nil || got != item.want) {
			t.Errorf("%s %s: got %q, %v; want %q", item.host, item.path, got, err, item.want)
		}
		if !item.ok && (err == nil || !errors.Is(err, ErrInvalid)) {
			t.Errorf("%s %s: expected ErrInvalid, got %q, %v", item.host, item.path, got, err)
		}
	}
	if _, err := (&RemoteFilesExecutor{}).remotePath(Source{Kind: SourceFiles, HostID: "web", Path: "/var/www"}); err == nil {
		t.Fatal("a host without configured roots must not be backed up")
	}
}

func TestRemoteFilesSourceOnlyForManagedHosts(t *testing.T) {
	if remoteFilesSource(Source{Kind: SourceFiles, Path: "/data"}) {
		t.Fatal("panel-local file sources are not remote")
	}
	if !remoteFilesSource(Source{Kind: SourceFiles, HostID: "h1", Path: "/data"}) {
		t.Fatal("a files source with a host is remote")
	}
	if remoteFilesSource(Source{Kind: SourceDatabase, HostID: "h1"}) {
		t.Fatal("only files sources use the remote files executor")
	}
}
