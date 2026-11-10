package runtimecontract

import "testing"

func TestDisplayVersion(t *testing.T) {
	cases := []struct{ product, build, want string }{
		{"1.0.0-rc.1", "v1.0.0-ab12cd3-r368", "1.0.0-rc.1 (r368)"},
		{"1.0.0", "v1.0.0-ab12cd3-r400+1234567890", "1.0.0 (r400)"},
		{"1.0.0-rc.1", "development", "1.0.0-rc.1"},
		{"", "development", "development"},
		{"", "v1.1.0-ab12cd3-r367", "v1.1.0-ab12cd3-r367"},
	}
	for _, c := range cases {
		if got := displayVersion(c.product, c.build); got != c.want {
			t.Errorf("displayVersion(%q, %q) = %q, want %q", c.product, c.build, got, c.want)
		}
	}
}
