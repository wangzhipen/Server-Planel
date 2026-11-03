package aitools

import "testing"

func TestRestoreSourceOnlyAcceptsEditBackupsOfTheSameFile(t *testing.T) {
	good := editBackupRoot + "/20261015-135011/etc/nginx/nginx.conf"
	if got, err := restoreSource("/etc/nginx/nginx.conf", good); err != nil || got != good {
		t.Fatalf("valid backup refused: %v", err)
	}
	fallback := editBackupFallback + "/20261015-135011/etc/nginx/nginx.conf"
	if got, err := restoreSource("/etc/nginx/nginx.conf", fallback); err != nil || got != fallback {
		t.Fatalf("backup in the fallback directory refused: %v", err)
	}
	for _, bad := range []string{
		"/tmp/nginx.conf",
		editBackupFallback + "/x/etc/nginx/nginx.conf",
		"/tmp/server-panel-ai-editsX/20261015-135011/etc/nginx/nginx.conf",
		editBackupRoot + "/20261015-135011/etc/hosts",
		editBackupRoot + "/x/etc/nginx/nginx.conf",
		editBackupRoot + "/20261015-135011/../../etc/nginx/nginx.conf",
		"",
	} {
		if _, err := restoreSource("/etc/nginx/nginx.conf", bad); err == nil {
			t.Fatalf("accepted %q", bad)
		}
	}
}
