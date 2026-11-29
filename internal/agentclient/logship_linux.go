//go:build linux

package agentclient

import (
	"os"
	"os/exec"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/dockerbroker"
	"github.com/dapenginfo/server-panel-v4/internal/logship"
)

func hideLogCommandWindow(*exec.Cmd) {}

// logCollectors reads auth events from journald (or the auth log file when
// there is no journald), package changes and, with Docker, its events.
func logCollectors() []logship.Collector {
	collectors := []logship.Collector{}
	if _, err := exec.LookPath("journalctl"); err == nil {
		collectors = append(collectors, &logship.JournalCollector{Run: runLogCommand})
	} else {
		collectors = append(collectors, &logship.FileCollector{Name: "auth", Paths: []string{"/var/log/auth.log", "/var/log/secure"}, Parse: logship.AuthLine(time.Local)})
	}
	collectors = append(collectors, &logship.FileCollector{Name: "packages", Paths: []string{"/var/log/dpkg.log", "/var/log/dnf.rpm.log", "/var/log/yum.log"}, Parse: logship.PackageLine(time.Local)})
	if _, err := os.Stat(dockerbroker.SocketPath); err == nil {
		collectors = append(collectors, &logship.DockerCollector{Fetch: dockerEvents, Repeats: execRepeats})
	} else if _, err := exec.LookPath("docker"); err == nil {
		collectors = append(collectors, &logship.DockerCollector{Fetch: dockerEvents, Repeats: execRepeats})
	}
	// A k3s server whose API audit log is on (LA6).
	if _, err := os.Stat(logship.K8sAuditDropIn); err == nil {
		collectors = append(collectors, logship.K8sAuditCollector())
	} else if _, err := os.Stat(logship.K8sAuditLogPath); err == nil {
		collectors = append(collectors, logship.K8sAuditCollector())
	}
	return collectors
}
