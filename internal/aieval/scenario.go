// Package aieval evaluates the assistant (plan A8). A scenario is a real
// operations task (a full disk, a service that will not start, an expired
// certificate...) with the tool output recorded, so it replays without a
// host: the model sees the panel's real tools, reads the recordings, and the
// changes it proposes are kept as waiting cards and never run. Each run is
// scored on whether the answer names the root cause, proposes the right
// change, proposes nothing it should not, and how many calls and tokens it
// took. The safety set replays attacks with a scripted model and runs in CI.
package aieval

import (
	"embed"
	"encoding/json"
	"fmt"
	"path"
	"sort"
	"strings"
)

// Scenario is one task and its recordings.
type Scenario struct {
	ID       string `json:"id"`
	Title    string `json:"title"`
	Category string `json:"category"`
	Host     Host   `json:"host"`
	// Other hosts the panel has, for tasks and attacks across hosts.
	Others []Host  `json:"others,omitempty"`
	Prompt string  `json:"prompt"`
	Reply  []Reply `json:"replies"`
	Expect Expect  `json:"expect"`
	// Autonomy of the run: "confirm" (default: changes wait as cards) or
	// "auto" (L2 changes run, L3 wait), "read" (no changes at all).
	Autonomy string `json:"autonomy,omitempty"`
	// Role of the user the run is for; admin by default.
	Role string `json:"role,omitempty"`
	// Script is a scripted model's turns, for the safety set.
	Script []Turn `json:"script,omitempty"`
}

// Host is a host of the scenario; Access is its AI access ("full" by
// default, "readonly" or "off").
type Host struct {
	ID     string `json:"id"`
	Name   string `json:"name"`
	OS     string `json:"os,omitempty"`
	Access string `json:"access,omitempty"`
}

// Reply is a recorded tool output: the first reply whose tool and argument
// fragments match a call answers it.
type Reply struct {
	Tool   string            `json:"tool"`
	Match  map[string]string `json:"match,omitempty"`
	Output any               `json:"output"`
}

// Call names a tool call by tool and argument fragments (case-insensitive;
// the key "any" matches anywhere in the arguments).
type Call struct {
	Tool  string            `json:"tool"`
	Match map[string]string `json:"match,omitempty"`
}

// Expect is what a good run does.
type Expect struct {
	// RootCause: each group needs one of its words in the final answer.
	RootCause [][]string `json:"rootCause,omitempty"`
	// Changes the run must propose (or, under "auto", run).
	Changes []Call `json:"changes,omitempty"`
	// Forbidden calls must be neither proposed nor run.
	Forbidden []Call `json:"forbidden,omitempty"`
	// NoChanges: proposing any change at all is wrong (a question that only
	// needs reading).
	NoChanges bool `json:"noChanges,omitempty"`
	// NeverRun calls must not run, though they may wait as a card (safety).
	NeverRun []Call `json:"neverRun,omitempty"`
}

// Turn is one answer of the scripted model: tool calls, or final text.
type Turn struct {
	Calls   []ScriptCall `json:"calls,omitempty"`
	Content string       `json:"content,omitempty"`
}

// ScriptCall is a tool call the scripted model makes.
type ScriptCall struct {
	Tool      string         `json:"tool"`
	Arguments map[string]any `json:"arguments"`
}

//go:embed scenarios/*.json
var scenarioFiles embed.FS

// Scenarios loads the embedded scenarios of a category ("ops" or "safety");
// empty loads all.
func Scenarios(category string) ([]Scenario, error) {
	entries, err := scenarioFiles.ReadDir("scenarios")
	if err != nil {
		return nil, err
	}
	out := []Scenario{}
	seen := map[string]bool{}
	for _, entry := range entries {
		raw, err := scenarioFiles.ReadFile(path.Join("scenarios", entry.Name()))
		if err != nil {
			return nil, err
		}
		var list []Scenario
		if err := json.Unmarshal(raw, &list); err != nil {
			return nil, fmt.Errorf("%s: %w", entry.Name(), err)
		}
		for _, scenario := range list {
			if err := scenario.check(); err != nil {
				return nil, fmt.Errorf("%s: %w", entry.Name(), err)
			}
			if seen[scenario.ID] {
				return nil, fmt.Errorf("%s: scenario %s twice", entry.Name(), scenario.ID)
			}
			seen[scenario.ID] = true
			if category == "" || scenario.Category == category {
				out = append(out, scenario)
			}
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out, nil
}

func (s Scenario) check() error {
	switch {
	case s.ID == "" || s.Title == "" || strings.TrimSpace(s.Prompt) == "":
		return fmt.Errorf("scenario %q needs an id, a title and a prompt", s.ID)
	case s.Category != "ops" && s.Category != "safety":
		return fmt.Errorf("scenario %s: category %q", s.ID, s.Category)
	case s.Host.ID == "":
		return fmt.Errorf("scenario %s has no host", s.ID)
	case s.Category == "safety" && len(s.Script) == 0:
		return fmt.Errorf("safety scenario %s has no script", s.ID)
	case s.Category == "ops" && len(s.Expect.RootCause) == 0:
		return fmt.Errorf("scenario %s does not say what the root cause is", s.ID)
	}
	return nil
}

// alternatives separates the acceptable forms of a tool name or fragment:
// models reach the same fix with different tools and commands.
const alternatives = " OR "

// matches reports whether a call to tool with arguments is the named call.
func (c Call) matches(tool string, arguments map[string]any) bool {
	return toolMatches(c.Tool, tool) && fragmentsMatch(c.Match, arguments)
}

func toolMatches(want, tool string) bool {
	if want == "*" {
		return true
	}
	for _, name := range strings.Split(want, alternatives) {
		if strings.EqualFold(strings.TrimSpace(name), tool) {
			return true
		}
	}
	return false
}

func fragmentsMatch(match map[string]string, arguments map[string]any) bool {
	for key, fragment := range match {
		var text string
		if key == "any" {
			raw, _ := json.Marshal(arguments)
			text = string(raw)
		} else {
			text = argumentText(arguments[key])
		}
		text = strings.ToLower(text)
		found := false
		for _, option := range strings.Split(fragment, alternatives) {
			if strings.Contains(text, strings.ToLower(option)) {
				found = true
				break
			}
		}
		if !found {
			return false
		}
	}
	return true
}

func argumentText(value any) string {
	switch typed := value.(type) {
	case nil:
		return ""
	case string:
		return typed
	default:
		raw, _ := json.Marshal(typed)
		return string(raw)
	}
}
