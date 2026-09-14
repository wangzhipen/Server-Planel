package agentclient

import (
	"bufio"
	"net"
	"strconv"
	"strings"
	"time"
)

// probeVNC confirms both a localhost listener and the RFB greeting. A TCP
// accept alone is not enough: stale wrappers and unrelated services must not
// be advertised as a usable desktop provider.
func probeVNC(ports []int) (int, bool, string) {
	for _, port := range ports {
		if port < 1 || port > 65535 {
			continue
		}
		conn, err := net.DialTimeout("tcp", net.JoinHostPort("127.0.0.1", strconv.Itoa(port)), time.Second)
		if err != nil {
			continue
		}
		_ = conn.SetReadDeadline(time.Now().Add(1200 * time.Millisecond))
		line, readErr := bufio.NewReader(conn).ReadString('\n')
		_ = conn.Close()
		banner := strings.TrimSpace(line)
		if readErr == nil && strings.HasPrefix(banner, "RFB ") {
			return port, true, banner
		}
		if timeoutErr, ok := readErr.(net.Error); ok && timeoutErr.Timeout() {
			return 0, false, "VNC_GREETING_TIMEOUT"
		}
	}
	return 0, false, ""
}
