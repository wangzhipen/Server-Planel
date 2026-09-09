//go:build windows

package agentclient

import "testing"

func TestCanonicalTestPathRejectsTraversalAndAllowsUnicodeWithinRoot(t *testing.T) {
	t.Setenv("PANEL_AGENT_ALLOWED_ROOTS", `C:\ServerPanel-V8-Test`)
	for _, value := range []string{`..\Windows\win.ini`, `D:\outside.txt`, "a\x00b"} {
		if _, err := CanonicalTestPath(value); err == nil {
			t.Fatalf("%q was accepted", value)
		}
	}
	path, err := CanonicalTestPath(`subdir\测试文件.txt`)
	if err != nil || path != `C:\ServerPanel-V8-Test\subdir\测试文件.txt` {
		t.Fatalf("path=%q err=%v", path, err)
	}
}
