package aiops

import (
	"errors"
	"testing"
)

func TestKnowledgeConfirmationRanksConfirmedFirst(t *testing.T) {
	store := NewKnowledgeStore()
	guess, err := store.Add("nginx 502 bad gateway", "restart php-fpm", "")
	if err != nil {
		t.Fatal(err)
	}
	checked, err := store.AddConfirmed("nginx 502 bad gateway", "raise the php-fpm pool size", "")
	if err != nil {
		t.Fatal(err)
	}
	if guess.Confirmed || !checked.Confirmed {
		t.Fatalf("confirmed flags: ai=%v manual=%v", guess.Confirmed, checked.Confirmed)
	}
	if hits := store.Search("nginx 502", 5); len(hits) != 2 || hits[0].ID != checked.ID {
		t.Fatalf("confirmed entry should rank first: %+v", hits)
	}
	if err := store.SetConfirmed(guess.ID, true); err != nil {
		t.Fatal(err)
	}
	if err := store.SetConfirmed("missing", true); !errors.Is(err, ErrKnowledgeNotFound) {
		t.Fatalf("missing entry = %v", err)
	}
}
