package hostsoft

import (
	"context"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/hosts"
)

// One -o per column: procps-ng 3.3 (CentOS 7) reads everything after the
// first "name=" in "-o a=,b=" as that column's header.

// Processes: the whole process tree, and one process in detail (command,
// executable, working directory, systemd unit, listening ports,
// connections, open files, environment with secrets masked, children).

// TreeProcess is one row of the process tree.
type TreeProcess struct {
	PID     int     `json:"pid"`
	PPID    int     `json:"ppid"`
	User    string  `json:"user"`
	CPU     float64 `json:"cpu"`
	Memory  float64 `json:"memory"`
	Name    string  `json:"name"`
	Command string  `json:"command"`
}

const treeScript = `command -v ps >/dev/null 2>&1 || { echo "__UNSUPPORTED__ 这台主机没有 ps"; exit 0; }
ps -e -o pid= -o ppid= -o user:32= -o pcpu= -o pmem= -o comm= -o args= 2>/dev/null | head -n 4000`

func parseTree(output string) []TreeProcess {
	out := []TreeProcess{}
	for _, line := range strings.Split(output, "\n") {
		fields := strings.Fields(line)
		if len(fields) < 6 {
			continue
		}
		pid, err1 := strconv.Atoi(fields[0])
		ppid, err2 := strconv.Atoi(fields[1])
		if err1 != nil || err2 != nil {
			continue
		}
		cpu, _ := strconv.ParseFloat(fields[3], 64)
		memory, _ := strconv.ParseFloat(fields[4], 64)
		item := TreeProcess{PID: pid, PPID: ppid, User: fields[2], CPU: cpu, Memory: memory, Name: fields[5]}
		if len(fields) > 6 {
			item.Command = clipFront(strings.Join(fields[6:], " "), 400)
		}
		out = append(out, item)
	}
	return out
}

func clipFront(value string, limit int) string {
	if len(value) > limit {
		return value[:limit] + "…"
	}
	return value
}

// Tree lists every process with its parent.
func (s *Service) Tree(ctx context.Context, user hosts.User, hostID string) ([]TreeProcess, error) {
	if s.isWindows(user, hostID) {
		return s.windowsTree(ctx, user, hostID)
	}
	output, err := s.run(ctx, user, hostID, treeScript, 30*time.Second)
	if err != nil {
		return nil, err
	}
	// The list holds the shell running this script too; leave it out.
	items := []TreeProcess{}
	for _, item := range parseTree(output) {
		if !strings.Contains(item.Command, "__UNSUPPORTED__ 这台主机没有 ps") {
			items = append(items, item)
		}
	}
	return items, nil
}

// Socket is a listening port or a connection.
type Socket struct {
	Protocol string `json:"protocol,omitempty"`
	Local    string `json:"local"`
	Peer     string `json:"peer,omitempty"`
}

// ProcessDetail is one process in depth.
type ProcessDetail struct {
	PID       int               `json:"pid"`
	PPID      int               `json:"ppid"`
	Name      string            `json:"name"`
	State     string            `json:"state"`
	User      string            `json:"user"`
	Threads   int               `json:"threads"`
	RSSKB     int64             `json:"rssKb"`
	Command   string            `json:"command"`
	Exe       string            `json:"exe"`
	Cwd       string            `json:"cwd"`
	Started   string            `json:"started"`
	Unit      string            `json:"unit,omitempty"`
	Env       map[string]string `json:"env"`
	Listening []Socket          `json:"listening"`
	Connected []Socket          `json:"connections"`
	Files     []string          `json:"files"`
	FileCount int               `json:"fileCount"`
	Children  []TreeProcess     `json:"children"`
}

const detailScript = `P=%d
[ -d /proc/$P ] || { echo "__FAILED__ 进程 $P 不存在，可能已经退出"; exit 0; }
echo __STATUS__; grep -E '^(Name|State|PPid|Threads|VmRSS):' /proc/$P/status
echo __CMD__; tr '\0' ' ' < /proc/$P/cmdline 2>/dev/null | head -c 4000; echo
echo __EXE__; readlink /proc/$P/exe 2>/dev/null
echo __CWD__; readlink /proc/$P/cwd 2>/dev/null
echo __START__; ps -o lstart= -p $P 2>/dev/null
echo __USER__; ps -o user:32= -p $P 2>/dev/null
echo __UNIT__; grep -o '[^/]*\.service' /proc/$P/cgroup 2>/dev/null | tail -n 1
echo __ENV__; tr '\0' '\n' < /proc/$P/environ 2>/dev/null | head -n 200 | cut -c1-400
echo __LISTEN__; ss -Hlntup 2>/dev/null | grep "pid=$P,"
echo __CONN__; ss -Htnp state established 2>/dev/null | grep "pid=$P," | head -n 200
echo __FILES__; ls -l /proc/$P/fd 2>/dev/null | awk 'NR>1 {print $NF}' | head -n 300
echo "__FDCOUNT__ $(ls /proc/$P/fd 2>/dev/null | wc -l)"
echo __CHILDREN__; ps -o pid= -o ppid= -o user:32= -o pcpu= -o pmem= -o comm= -o args= --ppid $P 2>/dev/null | head -n 50
echo __END__`

var (
	secretKey = regexp.MustCompile(`(?i)(pass|secret|token|key|credential|auth|cookie|session|private|dsn|database_url)`)
	sections  = regexp.MustCompile(`(?m)^__(STATUS|CMD|EXE|CWD|START|USER|UNIT|ENV|LISTEN|CONN|FILES|CHILDREN|END)__$`)
)

// maskEnv hides values whose names look secret.
func maskEnv(lines string) map[string]string {
	env := map[string]string{}
	for _, line := range strings.Split(lines, "\n") {
		key, value, ok := strings.Cut(line, "=")
		if !ok || key == "" {
			continue
		}
		if secretKey.MatchString(key) && value != "" {
			value = "••••••"
		}
		env[key] = value
	}
	return env
}

// parseSockets reads ss lines: the first two address-like fields are the
// local and the peer address.
func parseSockets(lines string, listening bool) []Socket {
	out := []Socket{}
	for _, line := range strings.Split(lines, "\n") {
		fields := strings.Fields(line)
		if len(fields) == 0 {
			continue
		}
		socket := Socket{}
		if fields[0] == "tcp" || fields[0] == "udp" {
			socket.Protocol = fields[0]
		} else if listening {
			continue
		} else {
			socket.Protocol = "tcp"
		}
		addresses := []string{}
		for _, field := range fields[1:] {
			if strings.HasPrefix(field, "users:") {
				break
			}
			if strings.Contains(field, ":") {
				addresses = append(addresses, field)
			}
		}
		if len(addresses) == 0 {
			continue
		}
		socket.Local = addresses[0]
		if len(addresses) > 1 && !listening {
			socket.Peer = addresses[1]
		}
		out = append(out, socket)
	}
	return out
}

func parseDetail(pid int, output string) ProcessDetail {
	detail := ProcessDetail{PID: pid, Env: map[string]string{}, Listening: []Socket{}, Connected: []Socket{}, Files: []string{}, Children: []TreeProcess{}}
	parts := map[string]string{}
	matches := sections.FindAllStringSubmatchIndex(output, -1)
	for index, match := range matches {
		end := len(output)
		if index+1 < len(matches) {
			end = matches[index+1][0]
		}
		parts[output[match[2]:match[3]]] = strings.TrimSpace(output[match[1]:end])
	}
	for _, line := range strings.Split(parts["STATUS"], "\n") {
		key, value, _ := strings.Cut(line, ":")
		value = strings.TrimSpace(value)
		switch key {
		case "Name":
			detail.Name = value
		case "State":
			detail.State = value
		case "PPid":
			detail.PPID, _ = strconv.Atoi(value)
		case "Threads":
			detail.Threads, _ = strconv.Atoi(value)
		case "VmRSS":
			detail.RSSKB, _ = strconv.ParseInt(strings.TrimSpace(strings.TrimSuffix(value, "kB")), 10, 64)
		}
	}
	detail.Command = strings.TrimSpace(parts["CMD"])
	detail.Exe, detail.Cwd = parts["EXE"], parts["CWD"]
	detail.Started, detail.User, detail.Unit = parts["START"], parts["USER"], parts["UNIT"]
	detail.Env = maskEnv(parts["ENV"])
	detail.Listening = parseSockets(parts["LISTEN"], true)
	detail.Connected = parseSockets(parts["CONN"], false)
	files, count, _ := strings.Cut(parts["FILES"], "__FDCOUNT__")
	for _, line := range strings.Split(strings.TrimSpace(files), "\n") {
		if line = strings.TrimSpace(line); line != "" {
			detail.Files = append(detail.Files, line)
		}
	}
	detail.FileCount, _ = strconv.Atoi(strings.TrimSpace(count))
	detail.Children = parseTree(parts["CHILDREN"])
	return detail
}

// Process reads one process in detail.
func (s *Service) Process(ctx context.Context, user hosts.User, hostID string, pid int) (ProcessDetail, error) {
	if pid < 1 || pid > 1<<22 {
		return ProcessDetail{}, invalid("PID 无效")
	}
	if s.isWindows(user, hostID) {
		return s.windowsProcess(ctx, user, hostID, pid)
	}
	output, err := s.run(ctx, user, hostID, strings.Replace(detailScript, "%d", strconv.Itoa(pid), 1), 30*time.Second)
	if err != nil {
		return ProcessDetail{}, err
	}
	return parseDetail(pid, output), nil
}
