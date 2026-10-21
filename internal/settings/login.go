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
	// Helpers are on unless switched off.
	QRLoginDisabled  bool `json:"qrLoginDisabled"`
	RememberDisabled bool `json:"rememberDisabled"`
	HideClientIP     bool `json:"hideClientIp"`
	HideVersion      bool `json:"hideVersion"`
}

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
	switch value.NoticeLevel {
	case "", "info":
		value.NoticeLevel = "info"
	case "warning":
	default:
		return LoginPage{}, fmt.Errorf("%w: notice level must be info or warning", ErrInvalid)
	}
	return value, nil
}
