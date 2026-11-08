package probe

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
)

// Assertions on an HTTP answer (a JSON field, a header, the body or the
// time it took) and multi-step API checks: requests that run before the
// main one, such as logging in, and hand values such as a token to the
// requests after them as {{name}}.

// Assertion is one expectation on an HTTP answer.
type Assertion struct {
	// Source: json (Path is a field path such as data.items[0].status or
	// items.# for a length), header (Path is the header name), body, or
	// time (total milliseconds).
	Source string `json:"source"`
	Path   string `json:"path,omitempty"`
	// Op: eq, ne, contains, notContains, exists, absent, gt, lt, regex.
	Op    string `json:"op"`
	Value string `json:"value,omitempty"`
}

// Extract keeps a value from a step's answer for the requests after it.
type Extract struct {
	Name   string `json:"name"`
	Source string `json:"source"` // json | header
	Path   string `json:"path"`
}

// Step is one request of a multi-step API check.
type Step struct {
	Name         string      `json:"name,omitempty"`
	Method       string      `json:"method,omitempty"`
	URL          string      `json:"url"`
	Headers      []string    `json:"headers,omitempty"`
	Body         string      `json:"body,omitempty"`
	ExpectStatus string      `json:"expectStatus,omitempty"`
	Assertions   []Assertion `json:"assertions,omitempty"`
	Extract      []Extract   `json:"extract,omitempty"`
}

const maxSteps = 6

var (
	assertOps    = map[string]bool{"eq": true, "ne": true, "contains": true, "notContains": true, "exists": true, "absent": true, "gt": true, "lt": true, "regex": true}
	variableName = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]{0,31}$`)
	placeholder  = regexp.MustCompile(`\{\{([A-Za-z_][A-Za-z0-9_]{0,31})\}\}`)
	pathPart     = regexp.MustCompile(`^([^\[\]]*)((?:\[\d+\])*)$`)
	indexPart    = regexp.MustCompile(`\[(\d+)\]`)
)

func normalizeAssertions(items []Assertion) ([]Assertion, error) {
	if len(items) > 20 {
		return nil, fmt.Errorf("%w: at most 20 assertions", ErrInvalid)
	}
	out := []Assertion{}
	for _, item := range items {
		item.Source = strings.ToLower(strings.TrimSpace(item.Source))
		item.Path = strings.TrimSpace(item.Path)
		item.Op = strings.TrimSpace(item.Op)
		if item.Source == "" && item.Path == "" && item.Value == "" {
			continue
		}
		if !assertOps[item.Op] {
			return nil, fmt.Errorf("%w: assertion operator %s", ErrInvalid, item.Op)
		}
		switch item.Source {
		case "json", "header":
			if item.Path == "" || len(item.Path) > 200 {
				return nil, fmt.Errorf("%w: a %s assertion needs a path", ErrInvalid, item.Source)
			}
		case "body", "time":
			item.Path = ""
		default:
			return nil, fmt.Errorf("%w: assertion source %s", ErrInvalid, item.Source)
		}
		if len(item.Value) > 500 {
			return nil, fmt.Errorf("%w: assertion value too long", ErrInvalid)
		}
		if item.Op == "regex" {
			if _, err := regexp.Compile(item.Value); err != nil {
				return nil, fmt.Errorf("%w: assertion pattern: %v", ErrInvalid, err)
			}
		}
		if item.Op == "gt" || item.Op == "lt" || item.Source == "time" {
			if _, err := strconv.ParseFloat(item.Value, 64); err != nil {
				return nil, fmt.Errorf("%w: %s compares numbers", ErrInvalid, item.Op)
			}
		}
		out = append(out, item)
	}
	return out, nil
}

func normalizeSteps(steps []Step) ([]Step, error) {
	if len(steps) > maxSteps {
		return nil, fmt.Errorf("%w: at most %d steps before the main request", ErrInvalid, maxSteps)
	}
	out := []Step{}
	for index, step := range steps {
		step.Name = strings.TrimSpace(step.Name)
		if step.Name == "" {
			step.Name = fmt.Sprintf("step %d", index+1)
		}
		// Each step is checked as an HTTP spec of its own.
		spec, err := Spec{Kind: KindHTTP, Target: step.URL, Method: step.Method, Headers: step.Headers, Body: step.Body, ExpectStatus: step.ExpectStatus}.Normalize()
		if err != nil {
			return nil, fmt.Errorf("%s: %w", step.Name, err)
		}
		step.URL, step.Method, step.Headers, step.Body, step.ExpectStatus = spec.Target, spec.Method, spec.Headers, spec.Body, spec.ExpectStatus
		if step.Assertions, err = normalizeAssertions(step.Assertions); err != nil {
			return nil, err
		}
		if len(step.Extract) > 10 {
			return nil, fmt.Errorf("%w: at most 10 values per step", ErrInvalid)
		}
		for _, item := range step.Extract {
			if !variableName.MatchString(item.Name) || (item.Source != "json" && item.Source != "header") || strings.TrimSpace(item.Path) == "" {
				return nil, fmt.Errorf("%w: values to keep need a name, json or header and a path", ErrInvalid)
			}
		}
		out = append(out, step)
	}
	return out, nil
}

// jsonValue walks a path such as data.items[0].id, $.a.b or items.#.
func jsonValue(document any, path string) (any, bool) {
	path = strings.TrimPrefix(strings.TrimPrefix(path, "$"), ".")
	current := document
	if path == "" {
		return current, true
	}
	for _, part := range strings.Split(path, ".") {
		if part == "#" {
			switch value := current.(type) {
			case []any:
				current = float64(len(value))
			case map[string]any:
				current = float64(len(value))
			default:
				return nil, false
			}
			continue
		}
		match := pathPart.FindStringSubmatch(part)
		if match == nil {
			return nil, false
		}
		if match[1] != "" {
			object, ok := current.(map[string]any)
			if !ok {
				return nil, false
			}
			if current, ok = object[match[1]]; !ok {
				return nil, false
			}
		}
		for _, index := range indexPart.FindAllStringSubmatch(match[2], -1) {
			list, ok := current.([]any)
			position, _ := strconv.Atoi(index[1])
			if !ok || position >= len(list) {
				return nil, false
			}
			current = list[position]
		}
	}
	return current, true
}

func textOf(value any) string {
	switch item := value.(type) {
	case nil:
		return "null"
	case string:
		return item
	case float64:
		return strconv.FormatFloat(item, 'f', -1, 64)
	case bool:
		return strconv.FormatBool(item)
	default:
		data, _ := json.Marshal(item)
		return string(data)
	}
}

// answer is what assertions look at.
type answer struct {
	body    []byte
	header  http.Header
	totalMs float64
	parsed  any
	jsonErr error
	decoded bool
}

func (a *answer) json() (any, error) {
	if !a.decoded {
		a.decoded = true
		a.jsonErr = json.Unmarshal(a.body, &a.parsed)
	}
	return a.parsed, a.jsonErr
}

// lookup finds the value an assertion or extraction reads.
func (a *answer) lookup(source, path string) (string, bool, error) {
	switch source {
	case "json":
		document, err := a.json()
		if err != nil {
			return "", false, fmt.Errorf("响应不是 JSON")
		}
		value, ok := jsonValue(document, path)
		return textOf(value), ok, nil
	case "header":
		if a.header == nil {
			return "", false, nil
		}
		values, ok := a.header[http.CanonicalHeaderKey(path)]
		return strings.Join(values, ", "), ok, nil
	case "time":
		return strconv.FormatFloat(a.totalMs, 'f', -1, 64), true, nil
	default:
		return string(a.body), true, nil
	}
}

func describe(item Assertion) string {
	switch item.Source {
	case "json":
		return "JSON " + item.Path
	case "header":
		return "响应头 " + item.Path
	case "time":
		return "响应时间"
	default:
		return "响应内容"
	}
}

// check applies the assertions in order and gives the first failure.
func (a *answer) check(items []Assertion) string {
	for _, item := range items {
		actual, found, err := a.lookup(item.Source, item.Path)
		if err != nil {
			return describe(item) + "：" + err.Error()
		}
		name := describe(item)
		if item.Source == "time" && item.Op != "gt" {
			item.Op = "lt"
		}
		switch item.Op {
		case "exists":
			if !found {
				return name + " 不存在"
			}
			continue
		case "absent":
			if found {
				return name + " 不应存在"
			}
			continue
		}
		if !found {
			return name + " 不存在"
		}
		shown := clip(actual, 120)
		switch item.Op {
		case "eq":
			if actual != item.Value {
				return fmt.Sprintf("%s 是「%s」，应为「%s」", name, shown, item.Value)
			}
		case "ne":
			if actual == item.Value {
				return fmt.Sprintf("%s 不应为「%s」", name, item.Value)
			}
		case "contains":
			if !strings.Contains(actual, item.Value) {
				return fmt.Sprintf("%s 不包含「%s」", name, item.Value)
			}
		case "notContains":
			if strings.Contains(actual, item.Value) {
				return fmt.Sprintf("%s 包含了「%s」", name, item.Value)
			}
		case "regex":
			if !regexp.MustCompile(item.Value).MatchString(actual) {
				return fmt.Sprintf("%s「%s」不匹配 %s", name, shown, item.Value)
			}
		case "gt", "lt":
			have, err := strconv.ParseFloat(actual, 64)
			want, _ := strconv.ParseFloat(item.Value, 64)
			if err != nil {
				return fmt.Sprintf("%s「%s」不是数字", name, shown)
			}
			if item.Op == "gt" && have <= want {
				return fmt.Sprintf("%s 是 %s，应大于 %s", name, shown, item.Value)
			}
			if item.Op == "lt" && have >= want {
				return fmt.Sprintf("%s 是 %s，应小于 %s", name, shown, item.Value)
			}
		}
	}
	return ""
}

// fill puts the kept values in place of {{name}}; unknown names stay.
func fill(text string, values map[string]string, escape bool) string {
	if len(values) == 0 {
		return text
	}
	return placeholder.ReplaceAllStringFunc(text, func(match string) string {
		value, ok := values[match[2:len(match)-2]]
		if !ok {
			return match
		}
		if escape {
			return url.QueryEscape(value)
		}
		return value
	})
}

// StepResult is how one step of a multi-step check went.
type StepResult struct {
	Name    string  `json:"name"`
	Code    int     `json:"code,omitempty"`
	Latency float64 `json:"latencyMs"`
	Error   string  `json:"error,omitempty"`
}

// runSteps runs the requests before the main one from the panel and gives
// the values they kept. A failing step fails the run.
func runSteps(ctx context.Context, spec Spec, result *Result) (map[string]string, bool) {
	values := map[string]string{}
	steps := []StepResult{}
	defer func() {
		if result.Detail == nil {
			result.Detail = map[string]any{}
		}
		result.Detail["steps"] = steps
	}()
	for _, step := range spec.Steps {
		request := Spec{Kind: KindHTTP, Target: fill(step.URL, values, true), Method: step.Method, Body: fill(step.Body, values, false), ExpectStatus: step.ExpectStatus, Timeout: spec.Timeout, AllowPrivate: spec.AllowPrivate, Assertions: step.Assertions}
		for _, line := range step.Headers {
			request.Headers = append(request.Headers, fill(line, values, false))
		}
		var sub Result
		got := panelRequest(ctx, request, &sub)
		entry := StepResult{Name: step.Name, Code: sub.Code, Latency: sub.Latency, Error: sub.Error}
		if sub.OK {
			for _, item := range step.Extract {
				value, found, _ := got.lookup(item.Source, item.Path)
				if !found {
					entry.Error = fmt.Sprintf("没有取到 %s（%s %s）", item.Name, item.Source, item.Path)
					break
				}
				values[item.Name] = value
			}
		}
		steps = append(steps, entry)
		if !sub.OK || entry.Error != "" {
			result.Error = "步骤「" + step.Name + "」失败：" + entry.Error
			if entry.Error == "" {
				result.Error = "步骤「" + step.Name + "」失败"
			}
			return nil, false
		}
		result.Latency += sub.Latency
	}
	return values, true
}

// withValues is the main request with the kept values filled in.
func withValues(spec Spec, values map[string]string) Spec {
	spec.Target = fill(spec.Target, values, true)
	spec.Body = fill(spec.Body, values, false)
	headers := make([]string, 0, len(spec.Headers))
	for _, line := range spec.Headers {
		headers = append(headers, fill(line, values, false))
	}
	spec.Headers = headers
	return spec
}

// parseHeaderDump reads curl -D output; after redirects the last response
// counts.
func parseHeaderDump(raw string) http.Header {
	header := http.Header{}
	for _, line := range strings.Split(strings.ReplaceAll(raw, "\r\n", "\n"), "\n") {
		if strings.HasPrefix(line, "HTTP/") {
			header = http.Header{}
			continue
		}
		if name, value, ok := strings.Cut(line, ":"); ok && strings.TrimSpace(name) != "" {
			header.Add(strings.TrimSpace(name), strings.TrimSpace(value))
		}
	}
	return header
}
