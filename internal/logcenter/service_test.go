package logcenter

import (
	"context"
	"strings"
	"testing"
	"time"
)

type memoryStore struct{ entries []Entry }

func (s *memoryStore) Record(_ context.Context, entry Entry) error {
	s.entries = append(s.entries, entry)
	return nil
}
func (s *memoryStore) List(_ context.Context, filter Filter) ([]Entry, int, error) {
	out := []Entry{}
	for _, item := range s.entries {
		if filter.Source == "" || item.Source == filter.Source {
			out = append(out, item)
		}
	}
	return out, len(out), nil
}

func TestRecordRejectsSecretsAndExportsSafeCSV(t *testing.T) {
	store := &memoryStore{}
	service := NewService(store)
	if err := service.Record(context.Background(), Entry{Source: "panel", Level: "info", Message: "password=hidden"}); err != ErrSecret {
		t.Fatalf("secret error = %v", err)
	}
	if err := service.Record(context.Background(), Entry{Source: "agent", Level: "info", Message: "heartbeat ok", CreatedAt: time.Unix(0, 0)}); err != nil {
		t.Fatal(err)
	}
	var output strings.Builder
	if err := service.ExportCSV(context.Background(), Filter{}, &output); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(output.String(), "password") || !strings.Contains(output.String(), "heartbeat ok") {
		t.Fatalf("unsafe csv: %s", output.String())
	}
}

func TestRecordRejectsAPIKeyVariants(t *testing.T) {
	service := NewService(&memoryStore{})
	for _, message := range []string{"API_KEY=hidden", "api key: hidden", "api-key=hidden", "apikey=hidden"} {
		if err := service.Record(context.Background(), Entry{Source: "panel", Level: "info", Message: message}); err != ErrSecret {
			t.Fatalf("message %q error = %v, want ErrSecret", message, err)
		}
	}
}
