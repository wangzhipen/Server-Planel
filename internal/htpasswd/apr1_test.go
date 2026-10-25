package htpasswd

import (
	"strings"
	"testing"
)

// Reference values from `openssl passwd -apr1 -salt …`.
func TestAPR1MatchesOpenSSL(t *testing.T) {
	cases := map[[2]string]string{
		{"secret123", "abcdefgh"}: "$apr1$abcdefgh$aQ26yFH6V5G5PJBY/utXg/",
		{"p@ss w0rd!", "Zx/9.q"}:  "$apr1$Zx/9.q$LcImsXihNIUwhKkxQONXe/",
	}
	for input, want := range cases {
		if got := apr1(input[0], input[1]); got != want {
			t.Fatalf("apr1(%q, %q) = %s, want %s", input[0], input[1], got, want)
		}
	}
	hash, err := APR1("x")
	if err != nil || !strings.HasPrefix(hash, "$apr1$") || len(hash) != 6+8+1+22 {
		t.Fatalf("hash=%q err=%v", hash, err)
	}
}
