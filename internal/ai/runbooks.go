package ai

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/dapenginfo/server-panel-v4/internal/runbook"
)

// A Runbook is a written procedure (预案) for a recurring job or incident:
// "disk almost full", "nginx returns 502", "rotate a certificate". The AI
// follows its steps on a chosen host, batching the changes into one plan.
type Runbook struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	Description string `json:"description,omitempty"`
	Steps       string `json:"steps"`
	// Actions are the executable form: commands with a check and a rollback
	// each, run in order on a host after the administrator approves them.
	Actions   []runbook.Step `json:"actions,omitempty"`
	UpdatedAt time.Time      `json:"updatedAt"`
}

const (
	runbooksKey      = "runbooks"
	maxRunbooks      = 50
	maxRunbookSteps  = 8000
	maxRunbookName   = 80
	maxRunbookDetail = 300
)

func (s *Service) Runbooks(ctx context.Context) []Runbook {
	items := []Runbook{}
	_ = s.Setting(ctx, runbooksKey, &items)
	return items
}

// SetRunbooks replaces the list. Entries without a name or steps are
// dropped, new ones get an id, and changed ones a fresh timestamp.
func (s *Service) SetRunbooks(ctx context.Context, items []Runbook) ([]Runbook, error) {
	if len(items) > maxRunbooks {
		return nil, ErrInvalid
	}
	previous := map[string]Runbook{}
	for _, item := range s.Runbooks(ctx) {
		previous[item.ID] = item
	}
	now := s.cfg.Now().UTC()
	out := make([]Runbook, 0, len(items))
	for _, item := range items {
		item.Name = clipRunes(strings.TrimSpace(item.Name), maxRunbookName)
		item.Description = clipRunes(strings.TrimSpace(item.Description), maxRunbookDetail)
		item.Steps = clipRunes(strings.TrimSpace(item.Steps), maxRunbookSteps)
		actions, err := runbook.Normalize(item.Actions)
		if err != nil {
			return nil, ErrInvalid
		}
		item.Actions = actions
		if item.Name == "" || item.Steps == "" && len(item.Actions) == 0 {
			continue
		}
		old, known := previous[item.ID]
		if !known {
			item.ID = newRunbookID()
		}
		item.UpdatedAt = old.UpdatedAt
		if !known || old.Name != item.Name || old.Description != item.Description || old.Steps != item.Steps || !sameActions(old.Actions, item.Actions) {
			item.UpdatedAt = now
		}
		out = append(out, item)
	}
	if err := s.SetSetting(ctx, runbooksKey, out); err != nil {
		return nil, err
	}
	return out, nil
}

// SaveRunbook adds a runbook or replaces the one with the same name.
func (s *Service) SaveRunbook(ctx context.Context, item Runbook) (Runbook, error) {
	items := s.Runbooks(ctx)
	replaced := false
	for index := range items {
		if strings.EqualFold(items[index].Name, strings.TrimSpace(item.Name)) {
			item.ID = items[index].ID
			// The AI writes the text form; executable steps stay.
			if len(item.Actions) == 0 {
				item.Actions = items[index].Actions
			}
			items[index] = item
			replaced = true
		}
	}
	if !replaced {
		item.ID = ""
		items = append(items, item)
	}
	saved, err := s.SetRunbooks(ctx, items)
	if err != nil {
		return Runbook{}, err
	}
	for _, entry := range saved {
		if strings.EqualFold(entry.Name, strings.TrimSpace(item.Name)) {
			return entry, nil
		}
	}
	return Runbook{}, ErrInvalid
}

// runbookTools lets the model look up a runbook by its situation and record
// a procedure that worked.
func (s *Service) runbookTools(admin bool) []LocalTool {
	if !s.extensions() {
		return nil
	}
	tools := []LocalTool{{
		Name: "runbook_list", ReadOnly: true,
		Description: "列出用户编写的运维预案（名称、适用场景和步骤）。处理故障或例行操作前先看有没有对应预案，有就按预案的步骤执行。",
		Parameters:  map[string]any{"type": "object", "properties": map[string]any{"query": map[string]any{"type": "string", "description": "按名称或场景筛选，可省略"}}},
		Run: func(ctx context.Context, call LocalCall) (any, error) {
			query := strings.ToLower(stringArgument(call.Arguments, "query"))
			items := []Runbook{}
			for _, item := range s.Runbooks(ctx) {
				if query == "" || strings.Contains(strings.ToLower(item.Name+" "+item.Description+" "+item.Steps), query) {
					items = append(items, item)
				}
			}
			return map[string]any{"runbooks": items}, nil
		},
	}}
	if admin {
		tools = append(tools, LocalTool{
			Name: "runbook_save", ReadOnly: false,
			Verify: func(_ context.Context, _ LocalCall, result any) Verification {
				if object, ok := result.(map[string]any); ok && object["saved"] == true {
					return Verification{OK: true, Detail: "预案已保存"}
				}
				return Verification{OK: false, Detail: "预案没有保存"}
			},
			NoUndo:       "预案只保存在面板里，可在 AI 运维中心编辑或删除",
			Description:  "把一套验证有效的操作步骤保存为预案（同名则更新），以后可一键在任意主机上执行。只在用户要求，或问题已确认解决且步骤可复用时使用。",
			Parameters:   map[string]any{"type": "object", "properties": map[string]any{"name": map[string]any{"type": "string", "description": "预案名称"}, "description": map[string]any{"type": "string", "description": "适用场景"}, "steps": map[string]any{"type": "string", "description": "编号的步骤，写清检查什么、改什么、怎么验证"}}, "required": []string{"name", "steps"}},
			NeedsConfirm: func(map[string]any) bool { return false },
			Run: func(ctx context.Context, call LocalCall) (any, error) {
				saved, err := s.SaveRunbook(ctx, Runbook{Name: stringArgument(call.Arguments, "name"), Description: stringArgument(call.Arguments, "description"), Steps: stringArgument(call.Arguments, "steps")})
				if err != nil {
					return nil, err
				}
				return map[string]any{"saved": true, "runbook": saved}, nil
			},
		})
	}
	return tools
}

func sameActions(a, b []runbook.Step) bool {
	left, _ := json.Marshal(a)
	right, _ := json.Marshal(b)
	return string(left) == string(right)
}

func newRunbookID() string {
	var raw [6]byte
	_, _ = rand.Read(raw[:])
	return "rb-" + hex.EncodeToString(raw[:])
}

func clipRunes(value string, limit int) string {
	if utf8.RuneCountInString(value) <= limit {
		return value
	}
	return string([]rune(value)[:limit])
}
