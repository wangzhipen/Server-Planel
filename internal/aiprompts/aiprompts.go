// Package aiprompts keeps saved prompts for the AI assistant: each user's own,
// and shared ones that administrators maintain for everyone. A prompt may hold
// {{placeholders}} the user fills in before it is sent.
package aiprompts

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"
	"unicode/utf8"
)

var (
	ErrInvalid  = errors.New("提示词需要标题和内容，标题不超过 80 个字，内容不超过 8000 个字")
	ErrNotFound = errors.New("提示词不存在")
	ErrDenied   = errors.New("只有管理员可以修改共享提示词")
	ErrFull     = errors.New("提示词数量已达上限（200 条）")
)

const (
	maxPrompts = 200
	maxTitle   = 80
	maxBody    = 8000
	sharedKey  = "ai.prompts.shared"
)

// KV is the settings store.
type KV interface {
	Get(ctx context.Context, key string) (string, bool, error)
	SetMany(ctx context.Context, values map[string]string) error
}

// Prompt is one saved prompt. Variables are the {{names}} in Body, in order.
type Prompt struct {
	ID        string   `json:"id"`
	Title     string   `json:"title"`
	Body      string   `json:"body"`
	Shared    bool     `json:"shared"`
	Variables []string `json:"variables"`
	UpdatedAt string   `json:"updatedAt"`
	UpdatedBy string   `json:"updatedBy,omitempty"`
	Uses      int      `json:"uses"`
}

// Actor is who is asking.
type Actor struct {
	ID, Name string
	Admin    bool
}

type Service struct {
	Store KV
	Now   func() time.Time
	mu    sync.Mutex
}

func (s *Service) now() time.Time {
	if s.Now != nil {
		return s.Now()
	}
	return time.Now()
}

func ownKey(userID string) string { return "ai.prompts.user." + userID }

var variablePattern = regexp.MustCompile(`\{\{\s*([^{}\n]{1,40}?)\s*\}\}`)

// Variables lists the distinct {{names}} in a prompt body, in order.
func Variables(body string) []string {
	seen := map[string]bool{}
	names := []string{}
	for _, match := range variablePattern.FindAllStringSubmatch(body, -1) {
		name := strings.TrimSpace(match[1])
		if name != "" && !seen[name] {
			seen[name] = true
			names = append(names, name)
		}
	}
	return names
}

func (s *Service) load(ctx context.Context, key string) ([]Prompt, error) {
	raw, ok, err := s.Store.Get(ctx, key)
	if err != nil || !ok || strings.TrimSpace(raw) == "" {
		return []Prompt{}, err
	}
	var list []Prompt
	if err := json.Unmarshal([]byte(raw), &list); err != nil {
		return []Prompt{}, nil
	}
	return list, nil
}

func (s *Service) save(ctx context.Context, key string, list []Prompt) error {
	encoded, err := json.Marshal(list)
	if err != nil {
		return err
	}
	return s.Store.SetMany(ctx, map[string]string{key: string(encoded)})
}

// List returns the shared prompts and the user's own, most used first.
func (s *Service) List(ctx context.Context, actor Actor) ([]Prompt, error) {
	shared, err := s.load(ctx, sharedKey)
	if err != nil {
		return nil, err
	}
	own, err := s.load(ctx, ownKey(actor.ID))
	if err != nil {
		return nil, err
	}
	for index := range shared {
		shared[index].Shared = true
	}
	for index := range own {
		own[index].Shared = false
	}
	all := append(own, shared...)
	for index := range all {
		all[index].Variables = Variables(all[index].Body)
	}
	sort.SliceStable(all, func(i, j int) bool {
		if all[i].Uses != all[j].Uses {
			return all[i].Uses > all[j].Uses
		}
		return all[i].Title < all[j].Title
	})
	return all, nil
}

// Save creates or updates a prompt. A shared prompt needs an administrator;
// an existing prompt keeps the list it is in.
func (s *Service) Save(ctx context.Context, actor Actor, input Prompt) (Prompt, error) {
	input.Title, input.Body = strings.TrimSpace(input.Title), strings.TrimSpace(input.Body)
	if input.Title == "" || input.Body == "" || utf8.RuneCountInString(input.Title) > maxTitle || utf8.RuneCountInString(input.Body) > maxBody {
		return Prompt{}, ErrInvalid
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	key := ownKey(actor.ID)
	shared := input.Shared
	if input.ID != "" {
		// Where it lives decides, not what the request claims.
		own, err := s.load(ctx, key)
		if err != nil {
			return Prompt{}, err
		}
		shared = indexOf(own, input.ID) < 0
	}
	if shared {
		if !actor.Admin {
			return Prompt{}, ErrDenied
		}
		key = sharedKey
	}
	list, err := s.load(ctx, key)
	if err != nil {
		return Prompt{}, err
	}
	at := s.now().UTC().Format(time.RFC3339)
	if input.ID == "" {
		if len(list) >= maxPrompts {
			return Prompt{}, ErrFull
		}
		input.ID = newID()
		input.Uses = 0
		list = append(list, Prompt{})
	} else if indexOf(list, input.ID) < 0 {
		return Prompt{}, ErrNotFound
	}
	index := indexOf(list, input.ID)
	if index < 0 {
		index = len(list) - 1
	}
	uses := list[index].Uses
	list[index] = Prompt{ID: input.ID, Title: input.Title, Body: input.Body, UpdatedAt: at, UpdatedBy: actor.Name, Uses: uses}
	if err := s.save(ctx, key, list); err != nil {
		return Prompt{}, err
	}
	result := list[index]
	result.Shared = shared
	result.Variables = Variables(result.Body)
	return result, nil
}

// Delete removes the user's own prompt, or a shared one for an administrator.
func (s *Service) Delete(ctx context.Context, actor Actor, id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, key := range []string{ownKey(actor.ID), sharedKey} {
		list, err := s.load(ctx, key)
		if err != nil {
			return err
		}
		index := indexOf(list, id)
		if index < 0 {
			continue
		}
		if key == sharedKey && !actor.Admin {
			return ErrDenied
		}
		return s.save(ctx, key, append(list[:index], list[index+1:]...))
	}
	return ErrNotFound
}

// Used counts one use, so the most used prompts come first.
func (s *Service) Used(ctx context.Context, actor Actor, id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, key := range []string{ownKey(actor.ID), sharedKey} {
		list, err := s.load(ctx, key)
		if err != nil {
			return err
		}
		if index := indexOf(list, id); index >= 0 {
			list[index].Uses++
			return s.save(ctx, key, list)
		}
	}
	return ErrNotFound
}

func indexOf(list []Prompt, id string) int {
	for index, item := range list {
		if item.ID == id {
			return index
		}
	}
	return -1
}

func newID() string {
	buffer := make([]byte, 8)
	_, _ = rand.Read(buffer)
	return "p-" + hex.EncodeToString(buffer)
}
