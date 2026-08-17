package directfile

import "testing"

func TestConfiguredRootsAreAbsoluteAndHostScoped(t *testing.T) {
	handler := &Handler{Roots: map[string][]string{
		"linux": {"/srv/panel", "relative", " /var/www "},
		"empty": {"relative"},
	}}
	if !handler.Available("linux") || handler.Available("empty") || handler.Available("unknown") {
		t.Fatal("Direct SFTP availability must be derived only from absolute server roots")
	}
	roots := normalizedRoots(handler.Roots["linux"])
	if len(roots) != 2 || roots[0] != "/srv/panel" || roots[1] != "/var/www" {
		t.Fatalf("normalized roots = %#v", roots)
	}
}

func TestRemotePathContainmentRejectsPrefixAndTraversalEscapes(t *testing.T) {
	for _, test := range []struct {
		root, candidate string
		want            bool
	}{
		{"/srv/panel", "/srv/panel", true},
		{"/srv/panel", "/srv/panel/data/file.txt", true},
		{"/srv/panel", "/srv/panel-other/file.txt", false},
		{"/srv/panel", "/srv/panel/../secret", false},
		{"C:/panel", "C:/panel/data/file.txt", true},
		{"C:/panel", "C:/panel-other/file.txt", false},
	} {
		if got := within(test.root, test.candidate); got != test.want {
			t.Fatalf("within(%q, %q) = %v, want %v", test.root, test.candidate, got, test.want)
		}
	}
}

func TestRemoteAbsoluteAcceptsSFTPWindowsVolumePaths(t *testing.T) {
	for _, value := range []string{"/srv/panel", "C:/panel"} {
		if !remoteAbsolute(value) {
			t.Fatalf("remote absolute path %q was rejected", value)
		}
	}
	if remoteAbsolute("relative/panel") {
		t.Fatal("relative remote path was accepted")
	}
}

func TestDirectFileErrorsDoNotExposeRemoteDetails(t *testing.T) {
	if got := clientMessage(errPathDenied); got != "file path is denied" {
		t.Fatalf("denied message = %q", got)
	}
	if got := clientMessage(errFileAction); got != "file operation is unsupported" {
		t.Fatalf("action message = %q", got)
	}
	if got := clientMessage(assertionError("/srv/panel/private")); got != "direct file operation failed" {
		t.Fatalf("remote error leaked as %q", got)
	}
}

type assertionError string

func (e assertionError) Error() string { return string(e) }
