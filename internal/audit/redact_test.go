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
		{"pull https://bob:pa55@reg.example.com/x", "pull https://bob:" + Placeholder + "@reg.example.com/x"},
		{"key sk-abcdefghijklmnopqrstuv used", "key " + Placeholder + " used"},
	}
	for _, c := range cases {
		if got := Redact(c.in); got != c.want {
			t.Errorf("Redact(%q) = %q, want %q", c.in, got, c.want)
		}
	}
	pem := "cert -----BEGIN RSA PRIVATE KEY-----\nMIIabc\n-----END RSA PRIVATE KEY----- done"
	if got := Redact(pem); strings.Contains(got, "MIIabc") || !strings.HasSuffix(got, " done") {
		t.Errorf("pem = %q", got)
	}
}
