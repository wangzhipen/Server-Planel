package audit

import (
	"strings"
	"testing"
)

func TestRedact(t *testing.T) {
	cases := []struct{ in, want string }{
		{"Secret default/db-pass updated", "Secret default/db-pass updated"},
		{"password reset for alice", "password reset for alice"},
		{"MYSQL_ROOT_PASSWORD=hunter2 PORT=3306", "MYSQL_ROOT_PASSWORD=" + Placeholder + " PORT=3306"},
		{`{"token":"abc","name":"x"}`, `{"token":` + Placeholder + `,"name":"x"}`},
		{"db_password: s3cr3t", "db_password: " + Placeholder},
		{"Authorization: Bearer eyJhbGciOiJIUzI1NiJ9.x.y", "Authorization: " + Placeholder},
		{"curl -H 'X-Api-Key: k123' https://a", "curl -H 'X-Api-Key: " + Placeholder + "' https://a"},
		{"grep -e 'passwd:x|failed password for root'", "grep -e 'passwd:" + Placeholder + " password for root'"},
		{"authorization: bearer " + Placeholder + " x", "authorization: bearer " + Placeholder + " x"},
		{"pull https://bob:pa55@reg.example.com/x", "pull https://bob:" + Placeholder + "@reg.example.com/x"},
		{"key sk-abcdefghijklmnopqrstuv used", "key " + Placeholder + " used"},
		// Package changes name packages, not secrets.
		{"libsecret-1-0:amd64", "libsecret-1-0:amd64"},
		{"python3-keyring:all upgraded", "python3-keyring:all upgraded"},
		{"api_token:all", "api_token:all"},
		{"api_token: hunter2", "api_token: " + Placeholder},
	}
	for _, c := range cases {
		if got := Redact(c.in); got != c.want {
			t.Errorf("Redact(%q) = %q, want %q", c.in, got, c.want)
		}
		if again := Redact(c.want); again != c.want {
			t.Errorf("redacted twice: %q became %q", c.want, again)
		}
	}
	pem := "cert -----BEGIN RSA PRIVATE KEY-----\nMIIabc\n-----END RSA PRIVATE KEY----- done"
	if got := Redact(pem); strings.Contains(got, "MIIabc") || !strings.HasSuffix(got, " done") {
		t.Errorf("pem = %q", got)
	}
}
