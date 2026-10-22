package hosts

import (
	"errors"
	"testing"
	"time"
)

type fixedLevel Level

func (f fixedLevel) HostLevel(User, string) (Level, error) { return Level(f), nil }

func TestRequireLevel(t *testing.T) {
	member := User{ID: "u1", Role: RoleMember}
	if err := RequireLevel(fixedLevel(LevelView), member, "h1", LevelView); err != nil {
		t.Fatalf("view needs nothing more: %v", err)
	}
	if err := RequireLevel(fixedLevel(LevelOperate), member, "h1", LevelManage); !errors.Is(err, ErrDenied) {
		t.Fatalf("operate must not pass manage, got %v", err)
	}
	if err := RequireLevel(fixedLevel(LevelManage), member, "h1", LevelManage); err != nil {
		t.Fatalf("manage passes manage: %v", err)
	}
	if err := RequireLevel(nil, member, "h1", LevelOperate); !errors.Is(err, ErrLevel) {
		t.Fatalf("without a checker only admins change, got %v", err)
	}
	if err := RequireLevel(nil, User{ID: "a", Role: RoleAdmin}, "h1", LevelManage); err != nil {
		t.Fatalf("admin always passes: %v", err)
	}
}

func TestRoleCapAndParse(t *testing.T) {
	cases := map[string]Level{RoleAdmin: LevelManage, RoleMember: LevelManage, RoleUser: LevelOperate, RoleReadOnly: LevelView, "other": LevelNone}
	for role, want := range cases {
		if got := RoleCap(role); got != want {
			t.Fatalf("RoleCap(%q) = %v, want %v", role, got, want)
		}
	}
	for text, want := range map[string]Level{"view": LevelView, "OPERATE": LevelOperate, "manage": LevelManage, "x": LevelNone} {
		if got := ParseLevel(text); got != want {
			t.Fatalf("ParseLevel(%q) = %v, want %v", text, got, want)
		}
	}
}

func TestGrantExpiry(t *testing.T) {
	past := time.Now().Add(-time.Hour).UTC()
	if at, ok := grantExpiry(past.Format(time.RFC3339)); !ok || !at.Before(time.Now()) {
		t.Fatalf("text expiry not parsed: %v %v", at, ok)
	}
	if _, ok := grantExpiry(nil); ok {
		t.Fatal("no expiry must mean none")
	}
	if _, ok := grantExpiry(past); !ok {
		t.Fatal("time expiry not read")
	}
}
