//go:build linux || windows

package agentclient

import (
	"bufio"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

// MySQL and MariaDB are reached over TCP on 127.0.0.1 first. Many installs
// also (or only) listen on a local socket: skip-networking, a bind address
// elsewhere, or a root account that may only log in through the socket
// (auth_socket / unix_socket, BaoTa's /tmp/mysql.sock). When TCP cannot
// connect, or refuses the login, the same command is tried through the
// socket the server actually uses.

var mysqlConfigFiles = []string{"/etc/my.cnf", "/etc/mysql/my.cnf", "/etc/mysql/mysql.conf.d/mysqld.cnf", "/etc/mysql/mariadb.conf.d/50-server.cnf", "/etc/my.cnf.d/server.cnf", "/etc/my.cnf.d/mariadb-server.cnf", "/www/server/mysql/my.cnf", "/usr/local/mysql/my.cnf"}

var mysqlSocketPaths = []string{"/var/lib/mysql/mysql.sock", "/var/run/mysqld/mysqld.sock", "/run/mysqld/mysqld.sock", "/tmp/mysql.sock", "/var/lib/mysql/mysqld.sock", "/www/server/mysql/mysql.sock", "/usr/local/mysql/mysql.sock"}

func isSocket(path string) bool {
	info, err := os.Stat(path)
	return err == nil && info.Mode()&os.ModeSocket != 0
}

// mysqlSocket finds the server's socket: one named in a config file first,
// then the usual locations.
func mysqlSocket() string {
	for _, file := range mysqlConfigFiles {
		handle, err := os.Open(file)
		if err != nil {
			continue
		}
		scanner := bufio.NewScanner(handle)
		for scanner.Scan() {
			line := strings.TrimSpace(scanner.Text())
			key, value, ok := strings.Cut(line, "=")
			if !ok || strings.TrimSpace(strings.ToLower(key)) != "socket" {
				continue
			}
			path := strings.Trim(strings.TrimSpace(value), `"'`)
			if filepath.IsAbs(path) && isSocket(path) {
				handle.Close()
				return path
			}
		}
		handle.Close()
	}
	for _, path := range mysqlSocketPaths {
		if isSocket(path) {
			return path
		}
	}
	return ""
}

func isMySQLClient(program string) bool {
	switch strings.TrimSuffix(strings.ToLower(filepath.Base(program)), ".exe") {
	case "mysql", "mariadb", "mysqldump", "mariadb-dump":
		return true
	}
	return false
}

// socketArgs replaces the TCP connection flags with the socket.
func socketArgs(args []string, socket string) []string {
	out := make([]string, 0, len(args))
	for i, arg := range args {
		if i > 0 && (arg == "--protocol=tcp" || strings.HasPrefix(arg, "--host=") || strings.HasPrefix(arg, "--port=")) {
			continue
		}
		out = append(out, arg)
		if i == 0 {
			out = append(out, "--protocol=socket", "--socket="+socket)
		}
	}
	return out
}

func tcpPort(args []string) int {
	for _, arg := range args {
		if value, ok := strings.CutPrefix(arg, "--port="); ok {
			port, _ := strconv.Atoi(value)
			return port
		}
	}
	return 0
}

// preferSocket switches to the socket up front when nothing listens on the
// TCP port; used where a retry is awkward (backup and restore streams).
func preferSocket(args []string) []string {
	if len(args) == 0 || !isMySQLClient(args[0]) {
		return args
	}
	if port := tcpPort(args); port > 0 {
		connection, err := net.DialTimeout("tcp", "127.0.0.1:"+strconv.Itoa(port), time.Second)
		if err == nil {
			connection.Close()
			return args
		}
	}
	if socket := mysqlSocket(); socket != "" {
		return socketArgs(args, socket)
	}
	return args
}

// retryOverSocket reports whether a failed TCP attempt should be tried
// again through the socket: it could not connect, or the login was refused
// (an account that may only log in locally).
func retryOverSocket(args []string, output string) (string, bool) {
	if len(args) == 0 || !isMySQLClient(args[0]) {
		return "", false
	}
	tcp := false
	for _, arg := range args {
		if arg == "--protocol=tcp" {
			tcp = true
		}
	}
	lower := strings.ToLower(output)
	failed := strings.Contains(lower, "can't connect") || strings.Contains(lower, "error 2003") || strings.Contains(lower, "error 2002") || strings.Contains(lower, "access denied") || strings.Contains(lower, "error 1045") || strings.Contains(lower, "error 1698")
	if !tcp || !failed {
		return "", false
	}
	socket := mysqlSocket()
	return socket, socket != ""
}
