package hostlimit

import (
	"strings"
	"testing"
)

func TestWrapLimitsPackageCommandsOnly(t *testing.T) {
	script := `if command -v dnf >/dev/null 2>&1; then $root_cmd dnf install -y -- x; else DEBIAN_FRONTEND=noninteractive apt-get update && apt-get remove -y y; fi
for p in dnf yum apt-get apk; do :; done
echo "dnf install failed"
fail "use yum install" || yum --setopt=a=b install z`
	wrapped := Wrap(script)
	for _, want := range []string{
		"command -v dnf >/dev/null",
		"$root_cmd $SPL dnf install -y",
		"DEBIAN_FRONTEND=noninteractive $SPL apt-get update",
		"$SPL apt-get remove -y y",
		"for p in dnf yum apt-get apk;",
		`echo "dnf install failed"`,
		`fail "use yum install" || $SPL yum --setopt=`,
	} {
		if !strings.Contains(wrapped, want) {
			t.Errorf("missing %q in:\n%s", want, wrapped)
		}
	}
	if !strings.HasPrefix(wrapped, Prefix) {
		t.Fatal("the prefix must come first")
	}
}

func TestPrefixIsSafeForFormatStrings(t *testing.T) {
	if strings.Contains(Prefix, "%") && strings.Contains(strings.ReplaceAll(Prefix, "${SPF%/*}", ""), "%") {
		t.Fatal("unexpected percent sign")
	}
}

func TestMessage(t *testing.T) {
	if Message("x\n__LOWMEM__ under") == "" || Message("__BUSY__") == "" || Message("all fine") != "" {
		t.Fatal("markers are not recognised")
	}
}
