// Package market is the multi-version software market: a server-owned
// catalog of languages, middleware, databases and network services, the
// compatibility rules that decide whether a host can run a version, and the
// install scripts that run on the host (Direct SSH with sudo, or the Agent's
// root broker). The package has no panel dependencies so the Agent compiles
// the same catalog and builds scripts itself from validated identifiers.
package market

import (
	"errors"
	"regexp"
	"sort"
	"strings"
)

var (
	ErrUnknownApp     = errors.New("market app is unknown")
	ErrInvalidVersion = errors.New("market version is invalid")
	ErrInvalidJob     = errors.New("market job id is invalid")
)

const (
	AppsRoot  = "/opt/server-panel/apps"
	DataRoot  = "/opt/server-panel/data"
	StateRoot = "/var/lib/server-panel-market"
	// SoftwarePrefix marks software tasks that belong to the market.
	SoftwarePrefix = "market:"
)

// Kind is how an app reaches the host.
type Kind string

const (
	KindBinary    Kind = "binary"    // official prebuilt archive
	KindSource    Kind = "source"    // official source, compiled on the host
	KindPackage   Kind = "package"   // distribution or vendor repository
	KindInstaller Kind = "installer" // official installer script
	KindCompose   Kind = "compose"   // Docker Compose app (needs Docker)
	KindStack     Kind = "stack"     // several market apps wired together
)

// ProbeVersion is what the current ProbeScript reports as "probe". Hosts
// whose Agent predates it do not know the newer kinds and apps.
const ProbeVersion = 2

// Need is another market app that must be on the host first.
type Need struct {
	App  string `json:"app"`
	Line string `json:"line"`
	// Name and Why explain the need in the install dialog.
	Name  string `json:"name"`
	Zh    string `json:"zh"`
	En    string `json:"en"`
	Ready bool   `json:"ready"`
}

// Component is one app a stack installs, in order.
type Component struct {
	App  string `json:"app"`
	Line string `json:"line"`
	Role string `json:"role"`
	// RoleEn is Role in English.
	RoleEn string `json:"roleEn"`
}

// Req is a host requirement. Zero values mean "no requirement".
type Req struct {
	MinGlibc    string   `json:"minGlibc,omitempty"`
	MinKernel   string   `json:"minKernel,omitempty"`
	MinMemoryMB int      `json:"minMemoryMb,omitempty"`
	MinDiskMB   int      `json:"minDiskMb,omitempty"`
	Arch        []string `json:"arch,omitempty"`
	Java        int      `json:"java,omitempty"`
	Gcc         int      `json:"gcc,omitempty"`
	MinEL       int      `json:"minEl,omitempty"`
	MaxEL       int      `json:"maxEl,omitempty"`
	Families    []string `json:"families,omitempty"`
	// Glibc217 marks lines whose official build needs a newer glibc but that
	// ship a separate glibc 2.17 build (Node.js unofficial builds, x64 only).
	Glibc217 bool `json:"glibc217,omitempty"`
	MinCPUs  int  `json:"minCpus,omitempty"`
	// AVX: the build needs the AVX instruction set (MongoDB 5+).
	AVX bool `json:"avx,omitempty"`
}

func (r Req) merge(o Req) Req {
	if o.MinGlibc != "" {
		r.MinGlibc = o.MinGlibc
	}
	if o.MinKernel != "" {
		r.MinKernel = o.MinKernel
	}
	if o.MinMemoryMB != 0 {
		r.MinMemoryMB = o.MinMemoryMB
	}
	if o.MinDiskMB != 0 {
		r.MinDiskMB = o.MinDiskMB
	}
	if len(o.Arch) > 0 {
		r.Arch = o.Arch
	}
	if o.Java != 0 {
		r.Java = o.Java
	}
	if o.Gcc != 0 {
		r.Gcc = o.Gcc
	}
	if o.MinEL != 0 {
		r.MinEL = o.MinEL
	}
	if o.MaxEL != 0 {
		r.MaxEL = o.MaxEL
	}
	if len(o.Families) > 0 {
		r.Families = o.Families
	}
	if o.Glibc217 {
		r.Glibc217 = true
	}
	if o.MinCPUs != 0 {
		r.MinCPUs = o.MinCPUs
	}
	if o.AVX {
		r.AVX = true
	}
	return r
}

// Line is a release series (Redis 7.4, JDK 21). Versions are filled by
// discovery; Fallback versions are known-good when a mirror is unreachable.
type Line struct {
	ID       string   `json:"id"`
	Label    string   `json:"label,omitempty"`
	LTS      bool     `json:"lts,omitempty"`
	EOL      bool     `json:"eol,omitempty"`
	Req      Req      `json:"requirements"`
	Versions []string `json:"versions"`
	Fallback []string `json:"-"`
}

type Unit struct {
	// Name overrides the generated unit (sp-<app>-<line>[-suffix]); package
	// apps use their distribution unit, which may differ by family.
	Name     string            `json:"name,omitempty"`
	ByFamily map[string]string `json:"-"`
	Suffix   string            `json:"suffix,omitempty"`
	Exec     string            `json:"-"`
	User     string            `json:"-"`
	Type     string            `json:"-"`
	WorkDir  string            `json:"-"`
	Env      []string          `json:"-"`
	Extra    []string          `json:"-"`
	NoStart  bool              `json:"-"` // enabled but left stopped (needs site config)
}

type recipe struct {
	// Select sets URLS, SUMS, SUMKIND (file|sums|go|adoptium|none), FORMAT
	// (tgz|txz|tbz|zip|raw|xz|war), STRIP, RAWNAME and optionally FILE.
	Select  string
	Deps    map[string]string // family -> packages needed before install
	Epel    bool              // RHEL family: packages come from EPEL
	Build   string            // source: runs in $SRC and installs into $PREFIX
	Install string            // installer: replaces download and extract
	Post    string            // configure; runs with $PREFIX populated
	Bins    []string          // relative to $PREFIX, linked into /usr/local/bin
	Profile []string          // lines for /etc/profile.d/sp-<app>.sh
	Units   []Unit
	Version string // prints the installed version
	Port    bool   // health check waits for $PORT
	// Packages (package kind): family -> package names; Repo sets up a vendor
	// repository first; Query is the package whose version is reported.
	Packages map[string]string
	Repo     string
	Query    map[string]string
	Bin      string // package kind: command reported as the binary
	Results  []string
	// AfterStart runs once the service is up (passwords, initial secrets);
	// Wait is how long the health check waits for $PORT (default 60s).
	AfterStart string
	Wait       int
	// Uninstall runs before the generic removal (installer kinds that
	// ship their own uninstaller).
	Uninstall string
	// compose apps
	compose *composeSpec
	// stacks: the shell that wires installed components together, and how
	// it is undone.
	Glue   string
	Unglue string
}

type discovery struct {
	// URL is fetched (with $LINE substituted when PerLine) and Pattern's
	// first group is a version.
	URL      string
	Pattern  string
	PerLine  bool
	AutoLine int // 1: major, 2: major.minor; discovered lines join Lines
	Keep     int // versions kept per line
	MaxLines int // newest auto lines kept
	MinLine  string
	// DirPattern finds the newest release directory under Dir.
	DirPattern string
	Stable     *regexp.Regexp
	// Second-stage: for python-build-standalone the newest release directory
	// is resolved first, then listed.
	Dir string
	// LineOf maps a version to its line when prefix matching does not fit.
	LineOf func(version string) string
}

type Entry struct {
	ID        string   `json:"id"`
	Name      string   `json:"name"`
	Category  string   `json:"category"`
	Summary   string   `json:"summary"`
	SummaryEn string   `json:"summaryEn"`
	Website   string   `json:"website,omitempty"`
	Kind      Kind     `json:"kind"`
	Lines     []Line   `json:"lines"`
	Ports     []int    `json:"ports,omitempty"`
	Sources   []string `json:"sources,omitempty"`
	Req       Req      `json:"requirements"`
	Tags      []string `json:"tags,omitempty"`
	Verified  string   `json:"checksum"` // publisher checksum, or "none"
	Services  []string `json:"services,omitempty"`
	// Components are what a stack installs; Notes explain what the user
	// gets and does next; Docker lists a compose app's images.
	Components []Component `json:"components,omitempty"`
	NotesZh    []string    `json:"notesZh,omitempty"`
	NotesEn    []string    `json:"notesEn,omitempty"`
	Images     []string    `json:"images,omitempty"`
	// Since is the probe version that knows this app; hosts reporting an
	// older probe run an Agent that cannot install it yet.
	Since int `json:"since,omitempty"`
	// Web apps are opened at http://host:port + URLPath once installed.
	Web       bool   `json:"web,omitempty"`
	URLPath   string `json:"urlPath,omitempty"`
	recipe    recipe
	discover  discovery
	versionRE *regexp.Regexp
}

type Category struct {
	ID string `json:"id"`
	Zh string `json:"zh"`
	En string `json:"en"`
}

var Categories = []Category{
	{"docker", "Docker 应用", "Docker apps"},
	{"stack", "一键部署环境", "Stacks"},
	{"cloud", "容器与云原生", "Containers & cloud native"},
	{"language", "编程语言", "Languages"},
	{"web", "Web 服务器", "Web servers"},
	{"database", "数据库", "Databases"},
	{"cache", "缓存", "Caches"},
	{"mq", "消息队列", "Message queues"},
	{"search", "搜索引擎", "Search"},
	{"monitoring", "监控", "Monitoring"},
	{"devops", "DevOps 与协作", "DevOps"},
	{"storage", "存储", "Storage"},
	{"network", "网络服务", "Network services"},
	{"security", "安全防护", "Security"},
	{"tools", "系统工具", "System tools"},
}

var defaultVersionRE = regexp.MustCompile(`^[0-9A-Za-z][0-9A-Za-z.+_-]{0,47}$`)
var jobRE = regexp.MustCompile(`^[0-9a-z][0-9a-z-]{7,63}$`)
var appRE = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,31}$`)

var index = map[string]*Entry{}

func init() {
	for i := range catalog {
		e := &catalog[i]
		if e.versionRE == nil {
			e.versionRE = defaultVersionRE
		}
		for j := range e.Lines {
			e.Lines[j].Versions = append([]string(nil), e.Lines[j].Fallback...)
		}
		for _, u := range e.recipe.Units {
			if u.Name != "" {
				e.Services = append(e.Services, u.Name)
			}
		}
		index[e.ID] = e
	}
}

// Apps returns a copy of the static catalog (versions are the fallbacks).
func Apps() []Entry {
	out := make([]Entry, len(catalog))
	for i, e := range catalog {
		out[i] = e.clone()
	}
	return out
}

func Get(id string) (Entry, bool) {
	e, ok := index[strings.TrimSpace(id)]
	if !ok {
		return Entry{}, false
	}
	return e.clone(), true
}

func (e Entry) clone() Entry {
	lines := make([]Line, len(e.Lines))
	for i, l := range e.Lines {
		l.Versions = append([]string(nil), l.Versions...)
		lines[i] = l
	}
	e.Lines = lines
	return e
}

// LineFor maps a version to its line: an exact ID, the longest ID that is a
// dotted prefix, the discovery LineOf hook, or (single-line apps) that line.
func (e Entry) LineFor(version string) (Line, bool) {
	if e.discover.LineOf != nil {
		if id := e.discover.LineOf(version); id != "" {
			for _, l := range e.Lines {
				if l.ID == id {
					return l, true
				}
			}
			return Line{ID: id, Req: e.lastLineReq()}, e.discover.AutoLine > 0
		}
	}
	best := -1
	for i, l := range e.Lines {
		if version == l.ID || strings.HasPrefix(version, l.ID+".") || strings.HasPrefix(version, l.ID+"u") || strings.HasPrefix(version, l.ID+"+") {
			if best < 0 || len(l.ID) > len(e.Lines[best].ID) {
				best = i
			}
		}
	}
	if best >= 0 {
		return e.Lines[best], true
	}
	if e.discover.AutoLine > 0 {
		if id := autoLine(version, e.discover.AutoLine); id != "" {
			return Line{ID: id, Req: e.lastLineReq()}, true
		}
	}
	if len(e.Lines) == 1 && (e.Lines[0].ID == "latest" || e.Lines[0].ID == "repo") {
		return e.Lines[0], true
	}
	return Line{}, false
}

func (e Entry) lastLineReq() Req {
	if len(e.Lines) == 0 {
		return Req{}
	}
	return e.Lines[len(e.Lines)-1].Req
}

func autoLine(version string, parts int) string {
	fields := strings.FieldsFunc(version, func(r rune) bool { return r == '.' || r == '-' || r == '+' })
	if len(fields) < parts {
		return ""
	}
	for _, f := range fields[:parts] {
		if f == "" || strings.Trim(f, "0123456789") != "" {
			return ""
		}
	}
	return strings.Join(fields[:parts], ".")
}

// ValidateVersion checks an install request without network access, so the
// Agent can apply the same rule.
func ValidateVersion(appID, version string) (Entry, Line, error) {
	e, ok := Get(appID)
	if !ok || !appRE.MatchString(appID) {
		return Entry{}, Line{}, ErrUnknownApp
	}
	version = strings.TrimSpace(version)
	if !e.versionRE.MatchString(version) {
		return Entry{}, Line{}, ErrInvalidVersion
	}
	line, ok := e.LineFor(version)
	if !ok || !defaultVersionRE.MatchString(line.ID) {
		return Entry{}, Line{}, ErrInvalidVersion
	}
	return e, line, nil
}

func ValidJob(job string) bool { return jobRE.MatchString(job) }

// Effective returns the merged requirement of an entry and line.
func (e Entry) Effective(line Line) Req { return e.Req.merge(line.Req) }

// AllSources is every download host the catalog uses, for the probe's
// reachability check.
func AllSources() []string {
	seen := map[string]bool{}
	var out []string
	for _, e := range catalog {
		for _, s := range e.Sources {
			if !seen[s] {
				seen[s] = true
				out = append(out, s)
			}
		}
	}
	sort.Strings(out)
	return out
}

func sortVersionsDesc(values []string) {
	sort.SliceStable(values, func(i, j int) bool { return compareVersion(values[i], values[j]) > 0 })
}

// compareVersion orders dotted versions numerically, tolerating suffixes.
func compareVersion(a, b string) int {
	pa, pb := versionParts(a), versionParts(b)
	for i := 0; i < len(pa) || i < len(pb); i++ {
		var x, y int
		if i < len(pa) {
			x = pa[i]
		}
		if i < len(pb) {
			y = pb[i]
		}
		if x != y {
			if x < y {
				return -1
			}
			return 1
		}
	}
	return strings.Compare(a, b)
}

func versionParts(v string) []int {
	var out []int
	n, in := 0, false
	for _, r := range v {
		if r >= '0' && r <= '9' {
			n = n*10 + int(r-'0')
			in = true
			continue
		}
		if in {
			out = append(out, n)
			n, in = 0, false
		}
		if r == '+' {
			break
		}
	}
	if in {
		out = append(out, n)
	}
	return out
}

// CompareVersions is compareVersion for callers outside the package.
func CompareVersions(a, b string) int { return compareVersion(a, b) }
