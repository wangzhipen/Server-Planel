package batchexec

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"
)

// Param is one {{name}} placeholder of a saved script.
type Param struct {
	Name    string `json:"name"`
	Label   string `json:"label,omitempty"`
	Default string `json:"default,omitempty"`
}

// Script is a saved command with placeholders, for the script library.
type Script struct {
	ID          string  `json:"id"`
	Name        string  `json:"name"`
	Description string  `json:"description,omitempty"`
	Body        string  `json:"body"`
	Params      []Param `json:"params"`
	// HostTags limits where the terminal offers the script: hosts with one
	// of these tag IDs. Empty offers it everywhere.
	HostTags  []string  `json:"hostTags"`
	UpdatedAt time.Time `json:"updatedAt"`
}

var placeholder = regexp.MustCompile(`\{\{\s*([A-Za-z_][A-Za-z0-9_]*)\s*\}\}`)

// Placeholders lists the distinct {{name}} placeholders of body in order.
func Placeholders(body string) []string {
	names := []string{}
	seen := map[string]bool{}
	for _, match := range placeholder.FindAllStringSubmatch(body, -1) {
		if !seen[match[1]] {
			seen[match[1]] = true
			names = append(names, match[1])
		}
	}
	return names
}

// Render fills body's placeholders. Values go in as written (the command
// is the administrator's own), but may not span lines, so one value cannot
// add a second command line unnoticed.
func Render(body string, params map[string]string) (string, error) {
	missing := []string{}
	for _, name := range Placeholders(body) {
		value, ok := params[name]
		if !ok || strings.TrimSpace(value) == "" {
			missing = append(missing, name)
			continue
		}
		if strings.ContainsAny(value, "\r\n\x00") || len(value) > 1000 {
			return "", fmt.Errorf("%w: parameter %s must be one line of at most 1000 bytes", ErrInvalid, name)
		}
	}
	if len(missing) > 0 {
		return "", fmt.Errorf("%w: missing parameters %s", ErrInvalid, strings.Join(missing, ", "))
	}
	return placeholder.ReplaceAllStringFunc(body, func(match string) string {
		return params[placeholder.FindStringSubmatch(match)[1]]
	}), nil
}

// NormalizeScript checks a script and keeps one Param per placeholder, with
// the labels and defaults given for them.
func NormalizeScript(script Script) (Script, error) {
	script.Name = strings.TrimSpace(script.Name)
	script.Description = strings.TrimSpace(script.Description)
	script.Body = strings.TrimSpace(script.Body)
	if script.Name == "" || len(script.Name) > 120 {
		return Script{}, fmt.Errorf("%w: name", ErrInvalid)
	}
	if len(script.Description) > 1000 {
		return Script{}, fmt.Errorf("%w: description", ErrInvalid)
	}
	if script.Body == "" || len(script.Body) > 8000 {
		return Script{}, fmt.Errorf("%w: script body", ErrInvalid)
	}
	given := map[string]Param{}
	for _, param := range script.Params {
		given[strings.TrimSpace(param.Name)] = param
	}
	params := []Param{}
	for _, name := range Placeholders(script.Body) {
		param := given[name]
		param.Name = name
		param.Label = clipBytes(strings.TrimSpace(param.Label), 80)
		if strings.ContainsAny(param.Default, "\r\n\x00") || len(param.Default) > 1000 {
			return Script{}, fmt.Errorf("%w: default of %s", ErrInvalid, name)
		}
		params = append(params, param)
	}
	script.Params = params
	tags := []string{}
	seen := map[string]bool{}
	for _, tag := range script.HostTags {
		tag = strings.TrimSpace(tag)
		if tag == "" || seen[tag] || len(tag) > 80 {
			continue
		}
		if len(tags) == 20 {
			return Script{}, fmt.Errorf("%w: at most 20 host tags", ErrInvalid)
		}
		seen[tag] = true
		tags = append(tags, tag)
	}
	script.HostTags = tags
	return script, nil
}

// ScriptStore keeps the script library in table batch_scripts.
type ScriptStore struct {
	db    *sql.DB
	once  sync.Once
	ready error
	now   func() time.Time
}

func NewScriptStore(db *sql.DB) *ScriptStore {
	return &ScriptStore{db: db, now: time.Now}
}

var ErrScriptNotFound = errors.New("script not found")

const maxScripts = 500

func (s *ScriptStore) ensure(ctx context.Context) error {
	if s == nil || s.db == nil {
		return errors.New("the script library is unavailable")
	}
	s.once.Do(func() {
		_, s.ready = s.db.ExecContext(ctx, `CREATE TABLE IF NOT EXISTS batch_scripts (id TEXT PRIMARY KEY, name TEXT NOT NULL, description TEXT NOT NULL DEFAULT '', body TEXT NOT NULL, params_json TEXT NOT NULL DEFAULT '[]', tags_json TEXT NOT NULL DEFAULT '[]', updated_at TEXT NOT NULL)`)
	})
	return s.ready
}

func (s *ScriptStore) List(ctx context.Context) ([]Script, error) {
	if err := s.ensure(ctx); err != nil {
		return nil, err
	}
	rows, err := s.db.QueryContext(ctx, `SELECT id,name,description,body,params_json,tags_json,updated_at FROM batch_scripts`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	items := []Script{}
	for rows.Next() {
		var item Script
		var params, tags, stamp string
		if err = rows.Scan(&item.ID, &item.Name, &item.Description, &item.Body, &params, &tags, &stamp); err != nil {
			return nil, err
		}
		if json.Unmarshal([]byte(params), &item.Params) != nil || item.Params == nil {
			item.Params = []Param{}
		}
		if json.Unmarshal([]byte(tags), &item.HostTags) != nil || item.HostTags == nil {
			item.HostTags = []string{}
		}
		item.UpdatedAt, _ = time.Parse(time.RFC3339Nano, stamp)
		items = append(items, item)
	}
	if err = rows.Err(); err != nil {
		return nil, err
	}
	sort.SliceStable(items, func(i, j int) bool { return strings.ToLower(items[i].Name) < strings.ToLower(items[j].Name) })
	return items, nil
}

// Save creates a script (empty ID) or replaces one.
func (s *ScriptStore) Save(ctx context.Context, script Script) (Script, error) {
	script, err := NormalizeScript(script)
	if err != nil {
		return Script{}, err
	}
	if err = s.ensure(ctx); err != nil {
		return Script{}, err
	}
	params, _ := json.Marshal(script.Params)
	tags, _ := json.Marshal(script.HostTags)
	script.UpdatedAt = s.now().UTC()
	stamp := script.UpdatedAt.Format(time.RFC3339Nano)
	if script.ID == "" {
		var count int
		if err = s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM batch_scripts`).Scan(&count); err != nil {
			return Script{}, err
		}
		if count >= maxScripts {
			return Script{}, fmt.Errorf("%w: the library holds at most %d scripts", ErrInvalid, maxScripts)
		}
		raw := make([]byte, 8)
		_, _ = rand.Read(raw)
		script.ID = hex.EncodeToString(raw)
		_, err = s.db.ExecContext(ctx, `INSERT INTO batch_scripts (id,name,description,body,params_json,tags_json,updated_at) VALUES (?,?,?,?,?,?,?)`, script.ID, script.Name, script.Description, script.Body, string(params), string(tags), stamp)
		return script, err
	}
	result, err := s.db.ExecContext(ctx, `UPDATE batch_scripts SET name=?,description=?,body=?,params_json=?,tags_json=?,updated_at=? WHERE id=?`, script.Name, script.Description, script.Body, string(params), string(tags), stamp, script.ID)
	if err != nil {
		return Script{}, err
	}
	if changed, _ := result.RowsAffected(); changed == 0 {
		return Script{}, ErrScriptNotFound
	}
	return script, nil
}

func (s *ScriptStore) Delete(ctx context.Context, id string) error {
	if err := s.ensure(ctx); err != nil {
		return err
	}
	result, err := s.db.ExecContext(ctx, `DELETE FROM batch_scripts WHERE id=?`, id)
	if err != nil {
		return err
	}
	if changed, _ := result.RowsAffected(); changed == 0 {
		return ErrScriptNotFound
	}
	return nil
}
