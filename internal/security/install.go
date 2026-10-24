package security

import (
	"context"
	"fmt"
	"strings"
	"time"
)

// toolPackages are the distribution packages for each tool. fail2ban on the
// RHEL family uses fail2ban-server so no firewalld-only defaults come along;
// the panel's jail file picks the ban method the host actually has.
var toolPackages = map[string]struct{ rpm, deb, apk, bin string }{
	"lynis":    {"lynis", "lynis", "lynis", "lynis"},
	"clamav":   {"clamav clamav-update", "clamav clamav-freshclam", "clamav", "clamscan"},
	"fail2ban": {"fail2ban-server", "fail2ban", "fail2ban", "fail2ban-client"},
	"rkhunter": {"rkhunter", "rkhunter", "rkhunter", "rkhunter"},
}

func installJobBody(tool string) (string, error) {
	packages, ok := toolPackages[tool]
	if !ok {
		return "", ErrInvalid
	}
	after := ""
	if tool == "clamav" {
		// The first signature download is large; a failure here is reported
		// but does not fail the install (scans retry the update).
		after = `command -v freshclam >/dev/null 2>&1 && { echo "== downloading virus signatures"; freshclam 2>&1 | tail -n 5; }`
	}
	return fmt.Sprintf(`RPM=%s; DEB=%s; APK=%s
if command -v apt-get >/dev/null 2>&1; then
  export DEBIAN_FRONTEND=noninteractive
  apt-get update -q 2>&1 | tail -n 3; apt-get install -y -q $DEB 2>&1 | tail -n 15 || exit 1
elif command -v dnf >/dev/null 2>&1 || command -v yum >/dev/null 2>&1; then
  PM=$(command -v dnf || command -v yum)
  if ! $PM install -y $RPM 2>&1 | tail -n 15 || ! rpm -q $RPM >/dev/null 2>&1; then
    echo "== enabling EPEL"; $PM install -y epel-release 2>&1 | tail -n 5
    $PM install -y --setopt=skip_if_unavailable=True $RPM 2>&1 | tail -n 15
    if ! rpm -q $RPM >/dev/null 2>&1; then
      . /etc/os-release; E=${VERSION_ID%%%%.*}; case $ID in alinux) E=$((E+5));; kylin) E=8;; esac
      if [ "$E" -ge 8 ] 2>/dev/null; then B=/etc/server-panel-repo-backup; mkdir -p $B; mv /etc/yum.repos.d/epel*.repo $B/ 2>/dev/null; U=https://mirrors.aliyun.com/epel
        printf '[epel]\nname=EPEL\nbaseurl=%%s/%%s/Everything/$basearch\ngpgkey=%%s/RPM-GPG-KEY-EPEL-%%s\n' $U $E $U $E >/etc/yum.repos.d/epel.repo; fi
      $PM install -y $RPM 2>&1 | tail -n 9; rpm -q $RPM >/dev/null 2>&1 || exit 1
    fi
  fi
elif command -v apk >/dev/null 2>&1; then
  apk add --no-cache $APK 2>&1 | tail -n 15 || exit 1
else echo "__NOPM__ no supported package manager"; exit 4; fi
command -v %s >/dev/null 2>&1 || { echo "the package installed but %s is not available"; exit 1; }
%s
echo __INSTALLED__`, shellQuote(packages.rpm), shellQuote(packages.deb), shellQuote(packages.apk), packages.bin, packages.bin, after), nil
}

// InstallTool installs Lynis, ClamAV or fail2ban in the background.
func (s *Service) InstallTool(ctx context.Context, hostID, tool, by string) (Job, error) {
	body, err := installJobBody(tool)
	if err != nil {
		return Job{}, err
	}
	name := "install-" + tool
	running, err := s.Store.Jobs(ctx, hostID, true, 20)
	if err != nil {
		return Job{}, err
	}
	for _, job := range running {
		if strings.HasPrefix(job.Tool, "install-") {
			return Job{}, ErrBusy // package managers lock; one install at a time
		}
	}
	job := Job{ID: "sec-" + newID(), HostID: hostID, Tool: name, Status: "running", StartedBy: by, StartedAt: s.now()}
	script, err := startJobScript(job.ID, body)
	if err != nil {
		return Job{}, err
	}
	output, _, err := s.run(ctx, hostID, script, 40*time.Second)
	if err != nil {
		return Job{}, err
	}
	if !strings.Contains(output, "__STARTED__") {
		return Job{}, fmt.Errorf("the install did not start: %s", clip(output, 200))
	}
	return job, s.Store.InsertJob(ctx, job)
}

func (s *Service) finishInstall(ctx context.Context, job Job, result jobResult) {
	now := s.now()
	_, _ = s.ToolStatus(ctx, job.HostID, true)
	if result.ExitCode == 0 && strings.Contains(result.Output, "__INSTALLED__") {
		_ = s.Store.FinishJob(ctx, job.ID, "done", nil, "", now)
		return
	}
	message := "installation failed"
	if strings.Contains(result.Output, "__NOPM__") {
		message = "no supported package manager (apt, dnf, yum or apk) on this host"
	} else if tail := strings.TrimSpace(result.Output); tail != "" {
		lines := strings.Split(tail, "\n")
		if len(lines) > 4 {
			lines = lines[len(lines)-4:]
		}
		message += ": " + strings.Join(lines, " | ")
	}
	_ = s.Store.FinishJob(ctx, job.ID, "failed", nil, clip(message, 600), now)
}
