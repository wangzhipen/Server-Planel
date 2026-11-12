package hostapps

import (
	"context"
	"strings"

	"github.com/dapenginfo/server-panel-v4/internal/hosts"
)

// Project is what a folder looks like to the wizard: candidate entry files
// per kind and the runtimes installed on the host.
type Project struct {
	Dir      string            `json:"dir"`
	Exists   bool              `json:"exists"`
	Owner    string            `json:"owner,omitempty"`
	Jars     []string          `json:"jars"`
	Node     []string          `json:"node"`
	Python   []string          `json:"python"`
	Binaries []string          `json:"binaries"`
	Venv     bool              `json:"venv"`
	Runtimes map[string]string `json:"runtimes"`
	// Suggested is the kind the files point to ("" when unclear).
	Suggested string `json:"suggested,omitempty"`
}

// Inspect looks at a project folder (top level and target/, build/, dist/).
func (s *Service) Inspect(ctx context.Context, user hosts.User, hostID, dir string) (Project, error) {
	dir = strings.TrimSpace(dir)
	if !pathPattern.MatchString(dir) || strings.Contains(dir, "..") || dir == "/" {
		return Project{}, invalid("工作目录要写绝对路径，例如 /opt/myapp")
	}
	script := `d=` + quote(dir) + `
printf '\n__RT__ java %s\n' "$(java -version 2>&1 | head -n 1)"
printf '__RT__ node %s\n' "$(node --version 2>/dev/null)"
printf '__RT__ python %s\n' "$(python3 --version 2>/dev/null)"
if [ -d "$d" ]; then
  printf '__DIR__ %s\n' "$(stat -c %U "$d")"
  for f in "$d"/*.jar "$d"/target/*.jar "$d"/build/libs/*.jar; do [ -f "$f" ] && printf '__JAR__ %s\n' "${f#$d/}"; done
  if [ -f "$d/package.json" ]; then
    m=$(sed -n 's/.*"main"[^"]*"\([^"]*\)".*/\1/p' "$d/package.json" | head -n 1)
    [ -n "$m" ] && printf '__NODE__ %s\n' "$m"
  fi
  for f in server.js app.js index.js main.js dist/main.js dist/index.js build/index.js; do [ -f "$d/$f" ] && printf '__NODE__ %s\n' "$f"; done
  for f in main.py app.py manage.py run.py wsgi.py server.py; do [ -f "$d/$f" ] && printf '__PY__ %s\n' "$f"; done
  { [ -d "$d/venv" ] || [ -d "$d/.venv" ]; } && echo '__VENV__'
  for f in "$d"/* "$d"/bin/*; do
    [ -f "$f" ] && [ -x "$f" ] || continue
    head -c 4 "$f" 2>/dev/null | grep -q 'ELF' && printf '__BIN__ %s\n' "${f#$d/}"
  done
fi
echo; echo __OK__
`
	output, err := s.run(ctx, user, hostID, script)
	if err != nil {
		return Project{}, err
	}
	return parseProject(dir, output), nil
}

func parseProject(dir, output string) Project {
	project := Project{Dir: dir, Jars: []string{}, Node: []string{}, Python: []string{}, Binaries: []string{}, Runtimes: map[string]string{}}
	for _, line := range markers(output, "__RT__ ") {
		name, version, _ := strings.Cut(line, " ")
		version = strings.TrimSpace(version)
		if version != "" && !strings.Contains(version, "not found") {
			project.Runtimes[name] = version
		}
	}
	if owner, ok := marker(output, "__DIR__"); ok {
		project.Exists, project.Owner = true, owner
	}
	unique := func(values []string) []string {
		seen, out := map[string]bool{}, []string{}
		for _, value := range values {
			value = strings.TrimSpace(value)
			if value != "" && !seen[value] && entryChars.MatchString(value) && len(out) < 20 {
				seen[value] = true
				out = append(out, value)
			}
		}
		return out
	}
	project.Jars = unique(markers(output, "__JAR__ "))
	project.Node = unique(markers(output, "__NODE__ "))
	project.Python = unique(markers(output, "__PY__ "))
	project.Binaries = unique(markers(output, "__BIN__ "))
	_, project.Venv = marker(output, "__VENV__")
	switch {
	case len(project.Jars) > 0:
		project.Suggested = "java"
	case len(project.Node) > 0:
		project.Suggested = "node"
	case len(project.Python) > 0:
		project.Suggested = "python"
	case len(project.Binaries) > 0:
		project.Suggested = "go"
	}
	return project
}
