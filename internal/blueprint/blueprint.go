// Package blueprint launches common things on a host from a recipe (design
// B): a static site, a reverse proxy, WordPress, a PHP site with a database,
// a project app, a market Docker app on a domain, or a database alone. A
// recipe names its parameters, read-only checks and ordered steps; each step
// calls the panel's own API as the person who started it (so validation,
// permissions and audit are the ones that page uses), then verifies, and
// knows how to undo what it created. The AI only picks a recipe and fills
// its parameters; it never runs the steps.
package blueprint

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
)

// Text is a message in Chinese and English.
type Text struct {
	Zh string `json:"zh"`
	En string `json:"en"`
}

func T(zh, en string) Text { return Text{Zh: zh, En: en} }

// Values are a run's parameters by name.
type Values map[string]string

// Param is one parameter of a blueprint.
type Param struct {
	Name     string   `json:"name"`
	Type     string   `json:"type"` // domain | port | path | name | app | text | enum
	Required bool     `json:"required"`
	Default  string   `json:"default,omitempty"`
	Options  []string `json:"options,omitempty"`
	Ask      Text     `json:"ask"`
}

// Facts are what the checks and steps know about the host before a run.
type Facts struct {
	Online      bool
	AccessFull  bool // the person (and the AI for them) may change this host
	Admin       bool // the person is a panel administrator
	Linux       bool
	Supported   bool // the system is in the compatibility matrix
	Installed   map[string]bool
	Nginx       string // installed | missing | foreign
	Sites       map[string]bool
	Databases   map[string]bool
	DBUsers     map[string]bool
	DBConnected bool   // the host's MySQL administrator connection is saved
	DBCred      string // that connection's credential id
	DBEngine    string // mysql | mariadb
	PortOwners  map[int]string
	DiskFreeMB  int64
	Resolves    bool // the domain points at this host
	MarketApps  map[string]bool
}

// Check is the result of one read-only check.
type Check struct {
	ID      string `json:"id"`
	Level   string `json:"level"` // pass | warn | block
	Message Text   `json:"message"`
}

const (
	Pass  = "pass"
	Warn  = "warn"
	Block = "block"
)

// Response is what a panel API route answered.
type Response struct {
	Status int
	Body   map[string]any
}

// OK: a 2xx answer that does not say success:false.
func (r Response) OK() bool {
	if r.Status < 200 || r.Status > 299 {
		return false
	}
	ok, present := r.Body["success"].(bool)
	return !present || ok
}

// Message is the route's own explanation of a failure.
func (r Response) Message() string {
	for _, key := range []string{"message", "error"} {
		if text, ok := r.Body[key].(string); ok && strings.TrimSpace(text) != "" {
			return text
		}
	}
	return "HTTP " + strconv.Itoa(r.Status)
}

// Caller calls one panel API route as the person who started the run.
type Caller func(ctx context.Context, method, path string, body any) (Response, error)

// Exec is what a step works with: the API, the parameters, the facts and the
// outputs of earlier steps (it adds its own).
type Exec struct {
	HostID string
	Values Values
	Facts  Facts
	Out    map[string]string
	Call   Caller
	// Wait is how long a step waits between polls (tests make it short).
	Wait time.Duration
}

// Do calls a route and returns its answer, or an error with the route's
// own message when it did not succeed.
func (x *Exec) Do(ctx context.Context, method, path string, body any) (Response, error) {
	response, err := x.Call(ctx, method, path, body)
	if err != nil {
		return response, err
	}
	if !response.OK() {
		return response, errors.New(response.Message())
	}
	return response, nil
}

// Step is one ordered step of a blueprint.
type Step struct {
	ID    string
	Title Text
	// Kind says what the step does to the host: install | create | config |
	// files | cert | backup | probe | credential.
	Kind string
	// Skip leaves a step out of this run (already installed, not an
	// administrator for a certificate...); Why says why.
	Skip func(v Values, f Facts) bool
	Why  Text
	Run  func(ctx context.Context, x *Exec) error
	// Undo removes what Run created; nil keeps it, for the reason Keep.
	Undo func(ctx context.Context, x *Exec) error
	Keep Text
	// Later: a failure leaves the step "later" and the run goes on (a
	// certificate for a domain that does not point here yet); the panel
	// tries it again every hour.
	Later bool
}

// Blueprint is a recipe.
type Blueprint struct {
	ID          string
	Version     string
	Name        Text
	Description Text
	Params      []Param
	Checks      []func(v Values, f Facts) Check
	Steps       []Step
	// Sheet is the delivery sheet: what to tell the person at the end.
	Sheet func(v Values, out map[string]string) []SheetLine
}

// SheetLine is one line of the delivery sheet. ValueEn is Value in English
// when the value is prose; empty, Value reads the same in both languages.
type SheetLine struct {
	Label   Text   `json:"label"`
	Value   string `json:"value"`
	ValueEn string `json:"valueEn,omitempty"`
	Link    string `json:"link,omitempty"`
}

// ErrNotFound: no such blueprint.
var ErrNotFound = errors.New("blueprint not found")

// InvalidError: the parameters are not valid.
type InvalidError struct{ Problems []Text }

func (e InvalidError) Error() string {
	parts := []string{}
	for _, problem := range e.Problems {
		parts = append(parts, problem.Zh)
	}
	return "参数不对：" + strings.Join(parts, "；")
}

var (
	domainPattern = regexp.MustCompile(`^[A-Za-z0-9](?:[A-Za-z0-9-]{0,61}[A-Za-z0-9])?(?:\.[A-Za-z0-9](?:[A-Za-z0-9-]{0,61}[A-Za-z0-9])?)+$`)
	namePattern   = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9_]{0,31}$`)
	pathPattern   = regexp.MustCompile(`^/[A-Za-z0-9._/-]{1,250}$`)
	appPattern    = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,62}$`)
)

// Resolve fills defaults (a default may name another parameter in braces:
// "/var/www/{domain}"; "{domain_}" is the domain as a database-style name)
// and validates every value.
func (b Blueprint) Resolve(input Values) (Values, error) {
	values := Values{}
	for key, value := range input {
		if b.param(key) != nil {
			values[key] = strings.TrimSpace(value)
		}
	}
	if domain := values["domain"]; domain != "" {
		values["domain"] = strings.ToLower(domain)
	}
	for _, param := range b.Params {
		if values[param.Name] != "" || param.Default == "" {
			continue
		}
		value, complete := param.Default, true
		if strings.Contains(value, "{domain_}") {
			if values["domain"] == "" {
				complete = false
			}
			value = strings.ReplaceAll(value, "{domain_}", DBName(values["domain"]))
		}
		for _, other := range b.Params {
			marker := "{" + other.Name + "}"
			if strings.Contains(value, marker) {
				if values[other.Name] == "" {
					complete = false
				}
				value = strings.ReplaceAll(value, marker, values[other.Name])
			}
		}
		if complete {
			values[param.Name] = value
		}
	}
	problems := []Text{}
	for _, param := range b.Params {
		value := values[param.Name]
		if value == "" {
			if param.Required {
				problems = append(problems, T("缺少"+param.Ask.Zh, "Missing "+param.Ask.En))
			}
			continue
		}
		if !validValue(param, value) {
			problems = append(problems, T(param.Ask.Zh+"不对："+value, param.Ask.En+" is not valid: "+value))
		}
	}
	if len(problems) > 0 {
		return values, InvalidError{Problems: problems}
	}
	return values, nil
}

// DBName turns a domain into a database-style name: blog.example.com →
// blog_example_com (at most 32 characters, starting with a letter).
func DBName(domain string) string {
	var builder strings.Builder
	for _, char := range strings.ToLower(domain) {
		switch {
		case char >= 'a' && char <= 'z', char >= '0' && char <= '9':
			builder.WriteRune(char)
		default:
			builder.WriteByte('_')
		}
	}
	name := strings.Trim(builder.String(), "_")
	if name == "" || name[0] < 'a' || name[0] > 'z' {
		name = "db_" + name
	}
	if len(name) > 32 {
		name = strings.TrimRight(name[:32], "_")
	}
	return name
}

func (b Blueprint) param(name string) *Param {
	for index := range b.Params {
		if b.Params[index].Name == name {
			return &b.Params[index]
		}
	}
	return nil
}

// Missing are the required parameters that have no value and no default,
// so the AI asks for all of them at once.
func (b Blueprint) Missing(input Values) []Param {
	values, _ := b.Resolve(input)
	missing := []Param{}
	for _, param := range b.Params {
		if param.Required && values[param.Name] == "" && param.Default == "" {
			missing = append(missing, param)
		}
	}
	return missing
}

func validValue(param Param, value string) bool {
	switch param.Type {
	case "domain":
		return len(value) <= 253 && domainPattern.MatchString(value)
	case "port":
		port, err := strconv.Atoi(value)
		return err == nil && port > 0 && port < 65536
	case "path":
		return pathPattern.MatchString(value) && !strings.Contains(value, "..") && !strings.Contains(value, "//") && !strings.HasPrefix(value, "/home/")
	case "name":
		return namePattern.MatchString(value)
	case "app":
		return appPattern.MatchString(value)
	case "enum":
		for _, option := range param.Options {
			if option == value {
				return true
			}
		}
		return false
	default:
		return len(value) <= 300 && !strings.ContainsAny(value, "\n\r\x00")
	}
}

// PlanStep is a step as the plan card shows it.
type PlanStep struct {
	ID       string `json:"id"`
	Title    Text   `json:"title"`
	Kind     string `json:"kind"`
	Skipped  bool   `json:"skipped,omitempty"`
	Why      *Text  `json:"why,omitempty"`
	Undoable bool   `json:"undoable"`
	Keep     *Text  `json:"keep,omitempty"`
	Later    bool   `json:"later,omitempty"`
}

// Plan is the confirmation card: the checks, what will be installed and
// created, and whether each step can be undone. Making it changes nothing.
type Plan struct {
	Blueprint string     `json:"blueprint"`
	Version   string     `json:"version"`
	Name      Text       `json:"name"`
	HostID    string     `json:"hostId"`
	Values    Values     `json:"values"`
	Checks    []Check    `json:"checks"`
	Steps     []PlanStep `json:"steps"`
	Blocked   bool       `json:"blocked"`
	Risk      string     `json:"risk"`
}

// MakePlan runs the checks and lays out the steps.
func (b Blueprint) MakePlan(hostID string, values Values, facts Facts) Plan {
	plan := Plan{Blueprint: b.ID, Version: b.Version, Name: b.Name, HostID: hostID, Values: values, Checks: []Check{}, Steps: []PlanStep{}, Risk: "L2"}
	for _, check := range append(append([]func(Values, Facts) Check{}, commonChecks...), b.Checks...) {
		result := check(values, facts)
		if result.ID == "" {
			continue
		}
		plan.Checks = append(plan.Checks, result)
		if result.Level == Block {
			plan.Blocked = true
		}
	}
	for _, step := range b.Steps {
		item := PlanStep{ID: step.ID, Title: step.Title, Kind: step.Kind, Undoable: step.Undo != nil, Later: step.Later}
		if step.Skip != nil && step.Skip(values, facts) {
			item.Skipped = true
			why := step.Why
			item.Why = &why
		}
		if step.Undo == nil {
			keep := step.Keep
			item.Keep = &keep
		}
		plan.Steps = append(plan.Steps, item)
	}
	return plan
}

// commonChecks run for every blueprint.
var commonChecks = []func(Values, Facts) Check{
	func(_ Values, f Facts) Check {
		if !f.Online {
			return Check{ID: "online", Level: Block, Message: T("主机不在线", "The host is offline")}
		}
		return Check{ID: "online", Level: Pass, Message: T("主机在线", "The host is online")}
	},
	func(_ Values, f Facts) Check {
		if !f.AccessFull {
			return Check{ID: "access", Level: Block, Message: T("你对这台主机没有操作权限，或 AI 对它的访问级别不是“完全”", "You may not change this host, or the AI's access level on it is not Full")}
		}
		return Check{ID: "access", Level: Pass, Message: T("有操作权限", "You may change this host")}
	},
	func(_ Values, f Facts) Check {
		if !f.Linux {
			return Check{ID: "system", Level: Block, Message: T("蓝图只支持 Linux 主机", "Blueprints support Linux hosts only")}
		}
		if !f.Supported {
			return Check{ID: "system", Level: Warn, Message: T("系统不在兼容矩阵内，可能有步骤失败", "The system is not in the compatibility matrix; some steps may fail")}
		}
		return Check{ID: "system", Level: Pass, Message: T("系统在兼容矩阵内", "The system is in the compatibility matrix")}
	},
}

// Lint is the static check of a blueprint: every step has a title in both
// languages, a known kind and a run; ids are unique; a step that cannot be
// undone says why. No step kind removes or reinstalls something that was
// there before, so nothing in a blueprint is riskier than L2.
func (b Blueprint) Lint() error {
	seen := map[string]bool{}
	allowed := map[string]bool{"install": true, "create": true, "config": true, "files": true, "cert": true, "backup": true, "probe": true, "credential": true}
	for _, step := range b.Steps {
		if step.ID == "" || seen[step.ID] || step.Run == nil || step.Title.Zh == "" || step.Title.En == "" || !allowed[step.Kind] {
			return fmt.Errorf("%s: step %q is incomplete", b.ID, step.ID)
		}
		if step.Undo == nil && (step.Keep.Zh == "" || step.Keep.En == "") {
			return fmt.Errorf("%s: step %q neither undoes nor says why it keeps", b.ID, step.ID)
		}
		if step.Skip != nil && (step.Why.Zh == "" || step.Why.En == "") {
			return fmt.Errorf("%s: step %q may be skipped without saying why", b.ID, step.ID)
		}
		seen[step.ID] = true
	}
	for _, param := range b.Params {
		if param.Ask.Zh == "" || param.Ask.En == "" {
			return fmt.Errorf("%s: parameter %q has no question", b.ID, param.Name)
		}
	}
	if b.Sheet == nil || b.Version == "" {
		return fmt.Errorf("%s: no delivery sheet or version", b.ID)
	}
	return nil
}

// Summary is a blueprint in a list.
type Summary struct {
	ID          string  `json:"id"`
	Version     string  `json:"version"`
	Name        Text    `json:"name"`
	Description Text    `json:"description"`
	Params      []Param `json:"params"`
	Steps       []Text  `json:"steps"`
}

func (b Blueprint) Summary() Summary {
	steps := []Text{}
	for _, step := range b.Steps {
		steps = append(steps, step.Title)
	}
	return Summary{ID: b.ID, Version: b.Version, Name: b.Name, Description: b.Description, Params: b.Params, Steps: steps}
}

// Catalog holds the built-in blueprints.
type Catalog struct{ items map[string]Blueprint }

func NewCatalog(items ...Blueprint) *Catalog {
	catalog := &Catalog{items: map[string]Blueprint{}}
	for _, item := range items {
		catalog.items[item.ID] = item
	}
	return catalog
}

func (c *Catalog) Get(id string) (Blueprint, error) {
	item, ok := c.items[strings.TrimSpace(id)]
	if !ok {
		return Blueprint{}, ErrNotFound
	}
	return item, nil
}

func (c *Catalog) All() []Blueprint {
	out := []Blueprint{}
	for _, item := range c.items {
		out = append(out, item)
	}
	sort.Slice(out, func(i, j int) bool { return order(out[i].ID) < order(out[j].ID) })
	return out
}

func (c *Catalog) List() []Summary {
	out := []Summary{}
	for _, item := range c.All() {
		out = append(out, item.Summary())
	}
	return out
}

func order(id string) int {
	for index, known := range []string{"static-site", "reverse-proxy", "wordpress", "php-mysql", "project-app", "market-app", "database"} {
		if known == id {
			return index
		}
	}
	return 99
}
