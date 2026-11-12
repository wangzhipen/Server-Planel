package market

import (
	"fmt"
	"sort"
	"strings"
)

// The public compatibility matrix: every market line checked against a set
// of reference systems with the same rules the market uses on a real host.
// docs/manual/software-compat.md is generated from it (see matrix_test.go).

// ReferenceSystem is a typical, freshly installed server: x86_64, 4 CPUs,
// 8 GB of memory, 50 GB free, systemd, root, Docker installed.
type ReferenceSystem struct {
	Name  string
	Facts Facts
}

func reference(name, id, like, version string, el int, family, kernel, glibc string, gcc string) ReferenceSystem {
	return ReferenceSystem{Name: name, Facts: Facts{
		OSID: id, OSLike: like, OSVersion: version, OSPretty: name, Family: family, EL: el,
		Kernel: kernel, Arch: "amd64", Libc: "glibc", Glibc: glibc, CPUs: 4, MemTotalMB: 8192, MemAvailMB: 7000, DiskFreeMB: 51200,
		Systemd: true, PM: map[string]string{"rhel": "dnf", "debian": "apt"}[family], Gcc: gcc, Root: true,
		Network: map[string]bool{}, Probe: 1 << 30, AVX: true, AVXKnown: true, Docker: "27.3.1", Compose: "2.29.7", DockerUp: true, Cgroup: "v2",
	}}
}

// ReferenceSystems are the columns of the matrix.
func ReferenceSystems() []ReferenceSystem {
	centos7 := reference("CentOS 7", "centos", "rhel fedora", "7", 7, "rhel", "3.10.0", "2.17", "4.8.5")
	centos7.Facts.PM, centos7.Facts.Cgroup = "yum", "v1"
	return []ReferenceSystem{
		centos7,
		reference("Rocky / Alma 8", "rocky", "rhel centos fedora", "8.10", 8, "rhel", "4.18.0", "2.28", "8.5.0"),
		reference("Rocky / Alma 9", "rocky", "rhel centos fedora", "9.5", 9, "rhel", "5.14.0", "2.34", "11.5.0"),
		reference("OpenCloudOS 9", "opencloudos", "rhel fedora", "9.2", 9, "rhel", "6.6.0", "2.38", "12.3.1"),
		reference("Debian 11", "debian", "", "11", 0, "debian", "5.10.0", "2.31", "10.2.1"),
		reference("Debian 12", "debian", "", "12", 0, "debian", "6.1.0", "2.36", "12.2.0"),
		reference("Ubuntu 20.04", "ubuntu", "debian", "20.04", 0, "debian", "5.4.0", "2.31", "9.4.0"),
		reference("Ubuntu 22.04", "ubuntu", "debian", "22.04", 0, "debian", "5.15.0", "2.35", "11.4.0"),
		reference("Ubuntu 24.04", "ubuntu", "debian", "24.04", 0, "debian", "6.8.0", "2.39", "13.2.0"),
	}
}

var matrixMark = map[string]string{"ok": "✓", "warn": "⚠", "deps": "＋", "blocked": "✗"}

// MatrixMarkdown renders the matrix as the manual page.
func MatrixMarkdown() string {
	systems := ReferenceSystems()
	var b strings.Builder
	b.WriteString("# 软件兼容矩阵\n\n")
	b.WriteString("<!-- 由 internal/market/matrix.go 生成，不要手改：UPDATE_COMPAT=1 go test ./internal/market/ -run TestCompatMatrixIsCurrent -->\n\n")
	b.WriteString("软件市场里每个版本线在常见系统上的安装条件，按市场安装前检查的同一套规则算出。参照机器：x86_64、4 核、8 GB 内存、50 GB 可用磁盘、systemd、root 权限、已装 Docker。你的主机在安装前还会按实际情况再检查一次（内存、磁盘、端口、网络）。\n\n")
	b.WriteString("- ✓ 可以直接安装\n- ⚠ 可以安装，但有提示（例如需要较新的内核特性或会使用兼容构建）\n- ＋ 会先自动安装依赖（例如 Java、编译器）\n- ✗ 不支持这个系统\n\n")
	b.WriteString("ARM64（aarch64）主机：大部分二进制和容器软件同样可用，以安装前检查为准。\n")
	categories := map[string][]Entry{}
	order := []string{}
	for _, entry := range Apps() {
		if _, ok := categories[entry.Category]; !ok {
			order = append(order, entry.Category)
		}
		categories[entry.Category] = append(categories[entry.Category], entry)
	}
	// The market's own category order and names.
	sorted := []string{}
	names := map[string]string{}
	for _, category := range Categories {
		names[category.ID] = category.Zh
		if _, ok := categories[category.ID]; ok {
			sorted = append(sorted, category.ID)
		}
	}
	for _, id := range order {
		if names[id] == "" {
			sorted = append(sorted, id)
			names[id] = id
		}
	}
	for _, category := range sorted {
		entries := categories[category]
		sort.SliceStable(entries, func(i, j int) bool { return entries[i].ID < entries[j].ID })
		fmt.Fprintf(&b, "\n## %s\n\n", category)
		b.WriteString("| 软件 | 版本线 |")
		for _, system := range systems {
			b.WriteString(" " + system.Name + " |")
		}
		b.WriteString("\n|---|---|" + strings.Repeat(":-:|", len(systems)) + "\n")
		for _, entry := range entries {
			checks := make([]AppCheck, len(systems))
			for i, system := range systems {
				checks[i] = Evaluate(entry, system.Facts, "direct")
			}
			for _, line := range entry.Lines {
				if len(line.Versions) == 0 {
					continue
				}
				statuses := make([]string, len(systems))
				usable := false
				for i := range systems {
					statuses[i] = "blocked"
					for _, check := range checks[i].Lines {
						if check.Line == line.ID {
							statuses[i] = check.Status
						}
					}
					usable = usable || statuses[i] != "blocked"
				}
				// Lines for special situations (such as replacing a distribution's
				// own Docker) do not apply to a fresh system.
				if !usable {
					continue
				}
				label := line.ID
				if line.LTS {
					label += " LTS"
				}
				if line.EOL {
					label += "（已停止维护）"
				}
				fmt.Fprintf(&b, "| %s | %s |", entry.Name, label)
				for _, status := range statuses {
					b.WriteString(" " + matrixMark[status] + " |")
				}
				b.WriteString("\n")
			}
		}
	}
	return b.String()
}
