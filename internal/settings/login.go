package settings

import (
	"context"
	"fmt"
	"strings"
)

const loginKey = "login.page"

// LoginPage is what the sign-in page shows besides the form: a title and
// subtitle, a notice (maintenance windows, who to call), the ICP filing
// number required for sites in mainland China, and which sign-in helpers
// are offered. The zero value is the default page with every helper on.
type LoginPage struct {
	Title       string `json:"title"`
	Subtitle    string `json:"subtitle"`
	Notice      string `json:"notice"`
	NoticeLevel string `json:"noticeLevel"` // info | warning
	Contact     string `json:"contact"`
	ICP         string `json:"icp"`
	// QRLogin offers sign-in by scanning with a signed-in phone. Off unless
	// turned on (team use turns it on at first-run setup).
	QRLogin bool `json:"qrLogin"`
	// The other helpers are on unless switched off.
	RememberDisabled bool `json:"rememberDisabled"`
	HideClientIP     bool `json:"hideClientIp"`
	HideVersion      bool `json:"hideVersion"`
	// Theme is the panel's default look for everyone who has not picked
	// one, the sign-in page included ("" = the built-in warm stone).
	Theme string `json:"theme"`
}

// Themes are the panel looks the interface ships (index.css data-palette).
var Themes = map[string]bool{"": true, "stone": true, "ocean": true, "graphite": true, "sakura": true, "forest": true}

// LoginPageSettings returns the sign-in page settings (zero = defaults).
func (s *Service) LoginPageSettings(ctx context.Context) (LoginPage, error) {
	value := LoginPage{}
	_, err := s.getJSON(ctx, loginKey, &value)
	return value, err
}

// SaveLoginPageSettings validates and stores the sign-in page settings.
func (s *Service) SaveLoginPageSettings(ctx context.Context, value LoginPage) (LoginPage, error) {
	value, err := normalizeLoginPage(value)
	if err != nil {
		return LoginPage{}, err
	}
	return value, s.setJSON(ctx, loginKey, value)
}

func normalizeLoginPage(value LoginPage) (LoginPage, error) {
	for _, field := range []struct {
		name  string
		value *string
		limit int
		lines bool
	}{
		{"title", &value.Title, 40, false},
		{"subtitle", &value.Subtitle, 80, false},
		{"notice", &value.Notice, 500, true},
		{"contact", &value.Contact, 120, false},
		{"ICP number", &value.ICP, 60, false},
	} {
		*field.value = strings.TrimSpace(*field.value)
		if len([]rune(*field.value)) > field.limit || strings.ContainsRune(*field.value, 0) || !field.lines && strings.ContainsAny(*field.value, "\r\n") {
			return LoginPage{}, fmt.Errorf("%w: %s is too long or has line breaks", ErrInvalid, field.name)
		}
	}
	value.Notice = strings.ReplaceAll(value.Notice, "\r\n", "\n")
	if !Themes[value.Theme] {
		return LoginPage{}, fmt.Errorf("%w: unknown theme", ErrInvalid)
	}
	if value.Theme == "stone" {
		value.Theme = ""
	}
	switch value.NoticeLevel {
	case "", "info":
		value.NoticeLevel = "info"
	case "warning":
	default:
		return LoginPage{}, fmt.Errorf("%w: notice level must be info or warning", ErrInvalid)
	}
	return value, nil
}
