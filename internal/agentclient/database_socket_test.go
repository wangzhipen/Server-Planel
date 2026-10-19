//go:build linux || windows

package agentclient

import (
	"strings"
	"testing"
)

// A TCP login the server refuses is tried again through the socket, with
// the connection flags swapped and everything else kept.
func TestMySQLFallsBackToTheSocket(t *testing.T) {
	args := []string{"/usr/bin/mysql", "--protocol=tcp", "--host=127.0.0.1", "--port=3306", "--user=root", "--batch", "--execute=SELECT 1"}
	got := strings.Join(socketArgs(args, "/tmp/mysql.sock"), " ")
	if got != "/usr/bin/mysql --protocol=socket --socket=/tmp/mysql.sock --user=root --batch --execute=SELECT 1" {
		t.Fatalf("socket args: %s", got)
	}
	original := mysqlSocketPaths
	defer func() { mysqlSocketPaths = original }()
	mysqlSocketPaths = nil
	if _, retry := retryOverSocket(args, "ERROR 1045 (28000): Access denied for user 'root'@'localhost'"); retry {
		t.Fatal("retried without any socket on the host")
	}
	if _, retry := retryOverSocket([]string{"/usr/bin/psql", "--host=127.0.0.1"}, "connection refused"); retry {
		t.Fatal("PostgreSQL is not a MySQL client")
	}
	if _, retry := retryOverSocket(args, "ERROR 1049 (42000): Unknown database 'x'"); retry {
		t.Fatal("an unknown database is not a connection problem")
	}
}
