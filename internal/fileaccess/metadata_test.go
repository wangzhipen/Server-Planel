package fileaccess

import (
	"os"
	"testing"
)

func TestPermissionMetadataDoesNotHideSpecialBits(t *testing.T) {
	if got := PermissionMetadata(0755 | os.ModeSetuid); got != "4755" {
		t.Fatalf("metadata=%s", got)
	}
	if got := PermissionMetadata(0640); got != "640" {
		t.Fatalf("metadata=%s", got)
	}
}

func TestPermissionModeRejectsPrivilegeAndShellSyntax(t *testing.T) {
	for _, input := range []string{"", "644\n", "0644", "4755", "888", "777;id", "u+x", "-R"} {
		if _, err := PermissionMode(input); err == nil {
			t.Fatalf("accepted %q", input)
		}
	}
	for _, input := range []string{"000", "600", "644", "755"} {
		mode, err := PermissionMode(input)
		if err != nil || PermissionText(mode) != input {
			t.Fatalf("mode %q: %o %v", input, mode, err)
		}
	}
}

func TestRevisionUsesExactBytes(t *testing.T) {
	if Revision([]byte("a\n")) == Revision([]byte("a")) {
		t.Fatal("newline lost")
	}
	if Revision(nil) != "e3b0c44298fc1c149afbf4c8996fb92427ae41e4649b934ca495991b7852b855" {
		t.Fatal("incorrect digest")
	}
}
