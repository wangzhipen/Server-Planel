package hostsoft

import (
	"context"
	"strings"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/hosts"
)

// Runtime is one command with the versions installed for it.
type Runtime struct {
	Name    string          `json:"name"`
	Current string          `json:"current"` // the path in use
	Version string          `json:"version"`
	Manual  bool            `json:"manual"`  // chosen by hand, not the highest priority
	Managed bool            `json:"managed"` // registered with alternatives, so it can switch
	Options []RuntimeOption `json:"options"`
}

type RuntimeOption struct {
	Path    string `json:"path"`
	Version string `json:"version"`
}

// RuntimeNames are the commands the panel offers to switch.
var RuntimeNames = []string{"php", "python3", "python", "java", "javac", "node", "go"}

// The version line of a binary: java prints it on stderr with -version.
const versionFunc = `V() { case "$2" in java|javac) "$1" -version 2>&1 | head -n 1 ;; go) "$1" version 2>&1 | head -n 1 ;; *) "$1" --version 2>&1 | head -n 1 ;; esac; }
if command -v update-alternatives >/dev/null 2>&1; then A=update-alternatives; elif command -v alternatives >/dev/null 2>&1; then A=alternatives; else A=; fi
`

const runtimesScript = versionFunc + `for n in ` + "php python3 python java javac node go" + `; do
  O=; [ -n "$A" ] && O=$($A --display $n 2>/dev/null)
  if [ -n "$O" ]; then
    C=$(printf '%s\n' "$O" | sed -n 's/.*link currently points to \(.*\)$/\1/p' | head -n 1)
    M=auto; printf '%s\n' "$O" | head -n 1 | grep -q 'manual' && M=manual
    printf 'R|%s|%s|%s|%s\n' "$n" "$C" "$M" "$(V "$C" $n)"
    printf '%s\n' "$O" | sed -n 's#^\(/[^ ]*\) - .*#\1#p' | while read -r p; do printf 'O|%s|%s|%s\n' "$n" "$p" "$(V "$p" $n)"; done
  elif p=$(command -v $n 2>/dev/null); then
    printf 'S|%s|%s|%s\n' "$n" "$p" "$(V "$p" $n)"
  fi
done
echo __END__
`

func parseRuntimes(output string) []Runtime {
	out := []Runtime{}
	index := map[string]int{}
	for _, line := range strings.Split(strings.ReplaceAll(output, "\r", ""), "\n") {
		parts := 4
		if strings.HasPrefix(line, "R|") {
			parts = 5
		}
		fields := strings.SplitN(line, "|", parts)
		if len(fields) < 4 {
			continue
		}
		version := strings.TrimSpace(fields[len(fields)-1])
		switch fields[0] {
		case "R":
			if len(fields) != 5 {
				continue
			}
			index[fields[1]] = len(out)
			out = append(out, Runtime{Name: fields[1], Current: fields[2], Manual: fields[3] == "manual", Managed: true, Version: version, Options: []RuntimeOption{}})
		case "S":
			out = append(out, Runtime{Name: fields[1], Current: fields[2], Version: version, Options: []RuntimeOption{{Path: fields[2], Version: version}}})
		case "O":
			if i, ok := index[fields[1]]; ok {
				out[i].Options = append(out[i].Options, RuntimeOption{Path: fields[2], Version: version})
			}
		}
	}
	return out
}

func (s *Service) Runtimes(ctx context.Context, user hosts.User, hostID string) ([]Runtime, error) {
	output, err := s.run(ctx, user, hostID, runtimesScript, 60*time.Second)
	if err != nil {
		return nil, err
	}
	return parseRuntimes(output), nil
}

// SwitchRuntime makes path the default for name; path must be one of the
// versions alternatives knows. An empty path goes back to automatic choice.
func (s *Service) SwitchRuntime(ctx context.Context, user hosts.User, hostID, name, path string) ([]Runtime, error) {
	runtimes, err := s.Runtimes(ctx, user, hostID)
	if err != nil {
		return nil, err
	}
	var target *Runtime
	for i := range runtimes {
		if runtimes[i].Name == name {
			target = &runtimes[i]
		}
	}
	if target == nil || !target.Managed {
		return nil, invalid("%s 没有登记到 alternatives，无法切换版本", name)
	}
	command := `$A --auto ` + shellQuote(name)
	if path != "" {
		found := false
		for _, option := range target.Options {
			found = found || option.Path == path
		}
		if !found {
			return nil, invalid("%s 不是 %s 已安装的版本", path, name)
		}
		command = `$A --set ` + shellQuote(name) + ` ` + shellQuote(path)
	}
	if _, err := s.run(ctx, user, hostID, versionFunc+`[ -n "$A" ] || { echo "__UNSUPPORTED__ alternatives not found"; exit 0; }
`+command+` 2>&1 || echo "__FAILED__ switching failed"`, 60*time.Second); err != nil {
		return nil, err
	}
	return s.Runtimes(ctx, user, hostID)
}
