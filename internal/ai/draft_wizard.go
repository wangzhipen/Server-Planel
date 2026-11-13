package ai

import (
	"encoding/json"
	"math"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"unicode/utf8"
)

// Wizard drafts (plan I9): "describe what you want" on the site, database,
// virtual machine and deployment wizards. The model fills the wizard's
// fields as one JSON object; every field is checked here against the shape
// the wizard accepts and anything else is dropped. Passwords are never
// filled. Nothing is created: the wizard shows the fields for the user to
// go through and submit.

type wizardField struct {
	kind    string // "string", "int" or "bool"
	pattern *regexp.Regexp
	enum    []string
	min     int
	max     int
	limit   int
	about   string
}

var (
	wizardDomain = regexp.MustCompile(`^[A-Za-z0-9](?:[A-Za-z0-9-]*[A-Za-z0-9])?(?:\.[A-Za-z0-9](?:[A-Za-z0-9-]*[A-Za-z0-9])?)*$`)
	wizardPath   = regexp.MustCompile(`^(?:/|[A-Za-z]:/)[A-Za-z0-9._\-/]*$`)
	wizardURL    = regexp.MustCompile(`^https?://[A-Za-z0-9._\-:/?=&%]+$`)
	wizardRepo   = regexp.MustCompile(`^(?:https?://|ssh://|git@)[A-Za-z0-9._\-:/@~]+$`)
)

var wizardKinds = map[string]map[string]wizardField{
	"wizard.site": {
		"domain": {kind: "string", pattern: wizardDomain, limit: 253, about: "domain name, e.g. blog.example.com"},
		"mode":   {kind: "string", enum: []string{"static", "php", "proxy"}, about: "static files, a PHP site or a reverse proxy"},
		"root":   {kind: "string", pattern: wizardPath, limit: 300, about: "absolute web root for static and php sites"},
		"proxy":  {kind: "string", pattern: wizardURL, limit: 300, about: "upstream URL for a proxy, e.g. http://127.0.0.1:3000"},
		"port":   {kind: "int", min: 1, max: 65535, about: "listening port, usually 80"},
		"backup": {kind: "bool", about: "back the site up daily"},
	},
	"wizard.database": {
		"name":       {kind: "string", pattern: regexp.MustCompile(`^[A-Za-z0-9_]{1,64}$`), about: "database name: letters, digits, underscores"},
		"user":       {kind: "string", pattern: regexp.MustCompile(`^[A-Za-z0-9_.-]{1,32}$`), about: "a new user for the database, or omit for none"},
		"permission": {kind: "string", limit: 64, about: "the user's privileges, one of the choices listed in the description"},
		"backup":     {kind: "bool", about: "back the database up daily"},
	},
	"wizard.vm": {
		"name":       {kind: "string", pattern: regexp.MustCompile(`^[a-z][a-z0-9-]{1,28}$`), about: "machine name: lowercase letters, digits and -"},
		"image":      {kind: "string", limit: 120, about: "one of the image ids listed in the description"},
		"count":      {kind: "int", min: 1, max: 10, about: "how many machines"},
		"cpus":       {kind: "int", min: 1, max: 64, about: "virtual CPUs"},
		"memoryMb":   {kind: "int", min: 512, max: 262144, about: "memory in MB"},
		"diskGb":     {kind: "int", min: 4, max: 2048, about: "disk in GB"},
		"username":   {kind: "string", pattern: regexp.MustCompile(`^[a-z_][a-z0-9_-]{0,31}$`), about: "login user"},
		"labNetwork": {kind: "bool", about: "join the lab network"},
		"start":      {kind: "bool", about: "start it when created"},
		"script":     {kind: "string", limit: 4000, about: "optional shell script run on first boot"},
	},
	"wizard.deploy": {
		"name":          {kind: "string", pattern: regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,40}$`), about: "app name: lowercase letters, digits, - and _"},
		"repo":          {kind: "string", pattern: wizardRepo, limit: 300, about: "git repository URL"},
		"branch":        {kind: "string", pattern: regexp.MustCompile(`^[A-Za-z0-9._/-]{1,100}$`), about: "branch, usually main"},
		"dir":           {kind: "string", pattern: wizardPath, limit: 300, about: "deploy directory, or omit for /opt/apps/<name>"},
		"build":         {kind: "string", limit: 2000, about: "optional build command run in the release directory"},
		"deploy":        {kind: "string", limit: 2000, about: "deploy command run in the release directory"},
		"healthUrl":     {kind: "string", pattern: wizardURL, limit: 300, about: "optional health check URL fetched on the host"},
		"healthSeconds": {kind: "int", min: 5, max: 600, about: "seconds to wait for the health check"},
		"keep":          {kind: "int", min: 1, max: 20, about: "releases kept"},
	},
}

func init() {
	for kind, fields := range wizardKinds {
		names := make([]string, 0, len(fields))
		for name := range fields {
			names = append(names, name)
		}
		sort.Strings(names)
		lines := make([]string, 0, len(names))
		for _, name := range names {
			field := fields[name]
			line := name + " (" + field.kind
			if len(field.enum) > 0 {
				line += ": " + strings.Join(field.enum, "|")
			}
			if field.kind == "int" {
				line += ", " + strconv.Itoa(field.min) + "–" + strconv.Itoa(field.max)
			}
			lines = append(lines, line+"): "+field.about)
		}
		draftKinds[kind] = "the fields of a creation wizard. value is a JSON object (not a string) with only these keys, each optional; leave out what the description does not decide, never invent secrets and never include passwords:\n" + strings.Join(lines, "\n")
	}
}

// parseWizardDraft reads a wizard draft and keeps only fields that fit.
func parseWizardDraft(kind, text string) (DraftResult, error) {
	fields := wizardKinds[kind]
	start, end := strings.Index(text, "{"), strings.LastIndex(text, "}")
	if fields == nil || start < 0 || end <= start {
		return DraftResult{}, ErrDraftUnreadable
	}
	var raw struct {
		Value json.RawMessage `json:"value"`
		Note  string          `json:"note"`
	}
	if err := json.Unmarshal([]byte(text[start:end+1]), &raw); err != nil {
		return DraftResult{}, ErrDraftUnreadable
	}
	var values map[string]any
	if err := json.Unmarshal(raw.Value, &values); err != nil {
		// Some models send the object as a JSON string.
		var encoded string
		if json.Unmarshal(raw.Value, &encoded) != nil || json.Unmarshal([]byte(stripFence(encoded)), &values) != nil {
			return DraftResult{}, ErrDraftUnreadable
		}
	}
	kept := map[string]any{}
	for name, value := range values {
		field, ok := fields[name]
		if !ok {
			continue
		}
		if clean, ok := field.accept(value); ok {
			kept[name] = clean
		}
	}
	if len(kept) == 0 {
		return DraftResult{}, ErrDraftUnreadable
	}
	encoded, _ := json.Marshal(kept)
	return DraftResult{Value: string(encoded), Note: strings.TrimSpace(raw.Note)}, nil
}

func (f wizardField) accept(value any) (any, bool) {
	switch f.kind {
	case "bool":
		typed, ok := value.(bool)
		return typed, ok
	case "int":
		number, ok := value.(float64)
		if !ok {
			if text, isText := value.(string); isText {
				var parsed float64
				if json.Unmarshal([]byte(strings.TrimSpace(text)), &parsed) != nil {
					return nil, false
				}
				number = parsed
			} else {
				return nil, false
			}
		}
		if number != math.Trunc(number) || number < float64(f.min) || number > float64(f.max) {
			return nil, false
		}
		return int(number), true
	default:
		text, ok := value.(string)
		if !ok {
			return nil, false
		}
		text = strings.TrimSpace(text)
		if text == "" || (f.limit > 0 && utf8.RuneCountInString(text) > f.limit) {
			return nil, false
		}
		if f.pattern != nil && !f.pattern.MatchString(text) {
			return nil, false
		}
		if len(f.enum) > 0 {
			for _, option := range f.enum {
				if text == option {
					return text, true
				}
			}
			return nil, false
		}
		return text, true
	}
}
