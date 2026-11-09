package security

import (
	"context"
	"fmt"
	"github.com/dapenginfo/server-panel-v4/internal/hostlimit"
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

// fail2banSourceVersion is installed from source where the distribution
// has no fail2ban package (Alibaba Cloud Linux 4 and similar).
const fail2banSourceVersion = "1.1.0"

// fail2banFromSource installs fail2ban with Python from its released source:
// through pip (which uses the host's own mirror) or else from GitHub, then a
// systemd unit when the source brings none. fail2ban is pure Python, so this
// works wherever python3 does. The journal module is added where the
// distribution has it; the SSH setup falls back to a log file without it.
const fail2banFromSource = `src_fallback() {
  command -v python3 >/dev/null || { echo "__NOPYTHON__ python3 is needed to install fail2ban from source"; return 1; }
  echo "== no fail2ban package here; installing fail2ban @VER@ from source"
  P=$(command -v dnf || command -v yum || command -v apt-get) && $SPL $P install -y -q python3-setuptools python3-systemd >/dev/null 2>&1
  T=$(mktemp -d) || return 1; cd "$T" || return 1
  { python3 -m pip download -q --no-deps --no-binary :all: fail2ban==@VER@ >/dev/null 2>&1 && mv fail2ban-@VER@.tar.gz f.tgz; } || curl -fsSL --max-time 180 -o f.tgz https://github.com/fail2ban/fail2ban/archive/refs/tags/@VER@.tar.gz || { echo "__SOURCE_UNAVAILABLE__ neither pip nor GitHub had fail2ban @VER@"; return 1; }
  tar -xzf f.tgz && cd fail2ban-@VER@ && $SPL python3 setup.py -q install --force 2>&1 | tail -n 5
  command -v fail2ban-server >/dev/null || { echo "__SOURCE_FAILED__ fail2ban @VER@ did not install"; return 1; }
  systemctl cat fail2ban >/dev/null 2>&1 || sed "s|@BINDIR@|$(dirname $(command -v fail2ban-server))|g" files/fail2ban.service.in > /etc/systemd/system/fail2ban.service
  cd /; rm -rf "$T"; systemctl daemon-reload; systemctl enable --now fail2ban >/dev/null 2>&1; return 0
}
`

func installJobBody(tool string) (string, error) {
	packages, ok := toolPackages[tool]
	if !ok {
		return "", ErrInvalid
	}
	// Only fail2ban has a way in without a package.
	fallback := "src_fallback() { return 1; }\n"
	if tool == "fail2ban" {
		fallback = strings.ReplaceAll(fail2banFromSource, "@VER@", fail2banSourceVersion)
	}
	after := ""
	if tool == "clamav" {
		// The first signature download is large; a failure here is reported
		// but does not fail the install (scans retry the update).
		after = `if command -v freshclam >/dev/null; then
  if command -v timeout >/dev/null; then $SPL timeout 180 freshclam; else $SPL freshclam; fi || echo __SIGNATURES_UNAVAILABLE__
else echo __SIGNATURES_UNAVAILABLE__; fi`
	}
	// The package manager runs at the lowest priority and, where systemd can,
	// in a memory-capped scope: reading repository metadata on a small host
	// can take hundreds of MB, and without a cap the whole host (the panel,
	// sshd) starves instead of the install failing. A mirror EPEL that still
	// cannot provide the package is taken out again, or every later dnf call
	// would load its metadata.
	return hostlimit.Prefix + fallback + fmt.Sprintf(`RPM=%s; DEB=%s; APK=%s; exec 2>&1
# A cancelled install or a restart can leave the EPEL fallback in place.
B=/etc/server-panel-repo-backup; Y=/etc/yum.repos.d; if [ -d $B ] && [ "$(ls -A $B 2>/dev/null)" ]; then rm -f $Y/epel.repo; mv $B/* $Y/ 2>/dev/null; fi; rmdir $B 2>/dev/null; B=
if command -v apt-get >/dev/null; then
  export DEBIAN_FRONTEND=noninteractive
  $SPL apt-get -o Acquire::Retries=1 -o Acquire::http::Timeout=15 -o Acquire::https::Timeout=15 update -q | tail -n 3; $SPL apt-get -o Acquire::Retries=1 -o Acquire::http::Timeout=15 -o Acquire::https::Timeout=15 install -y -q $DEB | tail -n 15 || exit 1
elif command -v dnf >/dev/null || command -v yum >/dev/null; then
  PM="$SPL $(command -v dnf || command -v yum) --setopt=timeout=15 --setopt=retries=1"
  . /etc/os-release
  case "$ID:$VERSION_ID" in alinux:4*) PM="$PM --disablerepo=epel*" ;; esac
  if ! $PM install -y $RPM | tail -n 15 || ! rpm -q --whatprovides $RPM >/dev/null 2>&1; then
    . /etc/os-release
    E=${VERSION_ID%%%%.*}
    case "$ID:$E" in
      rhel:8|rhel:9|rhel:10|centos:8|centos:9|centos:10|rocky:8|rocky:9|rocky:10|almalinux:8|almalinux:9|almalinux:10|ol:8|ol:9|ol:10)
        echo "== enabling compatible EPEL"
        $PM install -y epel-release | tail -n 5
        $PM install -y --setopt=skip_if_unavailable=True $RPM | tail -n 15
        rpm -q --whatprovides $RPM >/dev/null 2>&1 || { echo "__REPO_UNAVAILABLE__ compatible repositories could not provide this component"; src_fallback || exit 1; }
        ;;
      *) echo "__REPO_INCOMPATIBLE__ no compatible component package in the distribution repositories; refusing to guess an EPEL ABI"; src_fallback || exit 1 ;;
    esac
  fi
elif command -v apk >/dev/null; then
  $SPL apk add --no-cache $APK | tail -n 15 || exit 1
else echo __NOPM__; exit 4; fi
export PATH="$PATH:/usr/local/bin:/usr/local/sbin"
command -v %s >/dev/null || src_fallback || { echo "%s missing after install"; exit 1; }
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
	} else if limit := hostlimit.Message(result.Output); limit != "" {
		message = limit
	} else if strings.Contains(result.Output, "Killed") || result.ExitCode == 137 {
		message = "the package manager ran out of its memory share and was stopped so the host stays responsive; free some memory and try again"
	} else if tail := strings.TrimSpace(result.Output); tail != "" {
		lines := strings.Split(tail, "\n")
		if len(lines) > 4 {
			lines = lines[len(lines)-4:]
		}
		message += ": " + strings.Join(lines, " | ")
	}
	_ = s.Store.FinishJob(ctx, job.ID, "failed", nil, clip(message, 600), now)
}
