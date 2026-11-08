package aiprompts

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"
)

type memoryKV struct {
	mu   sync.Mutex
	data map[string]string
}

func (m *memoryKV) Get(_ context.Context, key string) (string, bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	value, ok := m.data[key]
	return value, ok, nil
}

func (m *memoryKV) SetMany(_ context.Context, values map[string]string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	for key, value := range values {
		m.data[key] = value
	}
	return nil
}

func TestPrompts(t *testing.T) {
	ctx := context.Background()
	service := &Service{Store: &memoryKV{data: map[string]string{}}}
	admin := Actor{ID: "u1", Name: "admin", Admin: true}
	user := Actor{ID: "u2", Name: "ops"}

	if _, err := service.Save(ctx, user, Prompt{Title: " ", Body: "x"}); !errors.Is(err, ErrInvalid) {
		t.Fatalf("empty title: %v", err)
	}
	if _, err := service.Save(ctx, user, Prompt{Title: "t", Body: strings.Repeat("长", maxBody+1)}); !errors.Is(err, ErrInvalid) {
		t.Fatalf("long body: %v", err)
	}
	if _, err := service.Save(ctx, user, Prompt{Title: "shared", Body: "x", Shared: true}); !errors.Is(err, ErrDenied) {
		t.Fatalf("user made a shared prompt: %v", err)
	}
	shared, err := service.Save(ctx, admin, Prompt{Title: "检查 {{主机}}", Body: "检查 {{主机}} 的 {{服务}}，再看 {{ 主机 }} 的日志", Shared: true})
	if err != nil || !shared.Shared || strings.Join(shared.Variables, ",") != "主机,服务" {
		t.Fatalf("shared %+v %v", shared, err)
	}
	own, err := service.Save(ctx, user, Prompt{Title: "mine", Body: "hello"})
	if err != nil || own.Shared {
		t.Fatalf("own %+v %v", own, err)
	}
	// A user cannot edit or delete the shared prompt, even claiming it is theirs.
	if _, err := service.Save(ctx, user, Prompt{ID: shared.ID, Title: "x", Body: "y"}); !errors.Is(err, ErrDenied) {
		t.Fatalf("user edited shared: %v", err)
	}
	if err := service.Delete(ctx, user, shared.ID); !errors.Is(err, ErrDenied) {
		t.Fatalf("user deleted shared: %v", err)
	}
	// Editing keeps the list: an own prompt stays own when the request says shared.
	edited, err := service.Save(ctx, user, Prompt{ID: own.ID, Title: "mine 2", Body: "hello again", Shared: true})
	if err != nil || edited.Shared || edited.Title != "mine 2" {
		t.Fatalf("edit %+v %v", edited, err)
	}
	if err := service.Used(ctx, user, own.ID); err != nil {
		t.Fatal(err)
	}
	list, err := service.List(ctx, user)
	if err != nil || len(list) != 2 || list[0].ID != own.ID || list[0].Uses != 1 || !list[1].Shared {
		t.Fatalf("list %+v %v", list, err)
	}
	other, _ := service.List(ctx, Actor{ID: "u3"})
	if len(other) != 1 || other[0].ID != shared.ID {
		t.Fatalf("another user sees %+v", other)
	}
	if err := service.Delete(ctx, user, own.ID); err != nil {
		t.Fatal(err)
	}
	if err := service.Delete(ctx, admin, shared.ID); err != nil {
		t.Fatal(err)
	}
	if err := service.Delete(ctx, admin, shared.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("deleted twice: %v", err)
	}
}
