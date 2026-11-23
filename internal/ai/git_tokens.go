package ai

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"time"
)

// Git platform tokens (DA10, D13): to open and read pull requests the
// assistant uses the person's own token for GitHub or Gitee. Each person
// keeps their own; it is sealed with the panel's key and never shown again,
// only its last characters.

var gitTokenTables = []string{
	`CREATE TABLE IF NOT EXISTS ai_git_tokens (user_id TEXT NOT NULL, platform TEXT NOT NULL, token_enc TEXT NOT NULL, login TEXT NOT NULL, hint TEXT NOT NULL, created_at TEXT NOT NULL, PRIMARY KEY (user_id, platform))`,
}

func init() { extensionTables = append(extensionTables, gitTokenTables...) }

// Git platforms with pull requests.
const (
	GitPlatformGitHub = "github"
	GitPlatformGitee  = "gitee"
)

// GitPlatforms are the platforms a token can be kept for.
var GitPlatforms = []string{GitPlatformGitHub, GitPlatformGitee}

var (
	// ErrGitPlatform: not a platform tokens are kept for.
	ErrGitPlatform = errorText("只支持 GitHub 和 Gitee")
	// ErrGitTokenMissing: the person has no token for the platform.
	ErrGitTokenMissing = errorText("还没有保存这个平台的访问令牌：请在 AI 助手的「扩展」→「Git 平台」里添加")
	// ErrGitTokenBox: tokens cannot be sealed on this panel.
	ErrGitTokenBox = errorText("面板没有配置加密密钥，不能保存访问令牌")
)

// GitTokenView is a kept token as the page shows it.
type GitTokenView struct {
	Platform  string `json:"platform"`
	Login     string `json:"login"`
	Hint      string `json:"hint"`
	CreatedAt string `json:"createdAt"`
}

// SetGitTokenBox attaches the key tokens are sealed with.
func (s *Service) SetGitTokenBox(box *SecretBox) {
	if s != nil {
		s.gitBox = box
	}
}

func validGitPlatform(platform string) bool {
	for _, item := range GitPlatforms {
		if item == platform {
			return true
		}
	}
	return false
}

// SaveGitToken keeps (or replaces) the person's token for a platform; login
// is the account the token belongs to, as the platform reported it.
func (s *Service) SaveGitToken(ctx context.Context, userID, platform, token, login string) (GitTokenView, error) {
	if !s.extensions() {
		return GitTokenView{}, ErrUnavailable
	}
	platform = strings.ToLower(strings.TrimSpace(platform))
	token = strings.TrimSpace(token)
	if !validGitPlatform(platform) {
		return GitTokenView{}, ErrGitPlatform
	}
	if token == "" || len(token) > 400 || strings.ContainsAny(token, " \r\n\t") {
		return GitTokenView{}, ErrInvalid
	}
	if !s.gitBox.available() {
		return GitTokenView{}, ErrGitTokenBox
	}
	sealed, err := s.gitBox.Seal(token)
	if err != nil {
		return GitTokenView{}, err
	}
	view := GitTokenView{Platform: platform, Login: clipRunes(strings.TrimSpace(login), 100), Hint: tokenHint(token), CreatedAt: formatTime(time.Now())}
	if _, err := s.db.ExecContext(ctx, `DELETE FROM ai_git_tokens WHERE user_id=? AND platform=?`, userID, platform); err != nil {
		return GitTokenView{}, err
	}
	if _, err := s.db.ExecContext(ctx, `INSERT INTO ai_git_tokens (user_id, platform, token_enc, login, hint, created_at) VALUES (?,?,?,?,?,?)`, userID, platform, sealed, view.Login, view.Hint, view.CreatedAt); err != nil {
		return GitTokenView{}, err
	}
	return view, nil
}

// GitTokens are the person's kept tokens, without their values.
func (s *Service) GitTokens(ctx context.Context, userID string) ([]GitTokenView, error) {
	out := []GitTokenView{}
	if !s.extensions() {
		return out, ErrUnavailable
	}
	rows, err := s.db.QueryContext(ctx, `SELECT platform, login, hint, created_at FROM ai_git_tokens WHERE user_id=? ORDER BY platform`, userID)
	if err != nil {
		return out, err
	}
	defer rows.Close()
	for rows.Next() {
		var view GitTokenView
		if err := rows.Scan(&view.Platform, &view.Login, &view.Hint, &view.CreatedAt); err != nil {
			return out, err
		}
		out = append(out, view)
	}
	return out, rows.Err()
}

// GitToken opens the person's token for a platform, for a call to it.
func (s *Service) GitToken(ctx context.Context, userID, platform string) (string, error) {
	if !s.extensions() {
		return "", ErrUnavailable
	}
	var sealed string
	err := s.db.QueryRowContext(ctx, `SELECT token_enc FROM ai_git_tokens WHERE user_id=? AND platform=?`, userID, platform).Scan(&sealed)
	if errors.Is(err, sql.ErrNoRows) {
		return "", ErrGitTokenMissing
	}
	if err != nil {
		return "", err
	}
	token, err := s.gitBox.Open(sealed)
	if err != nil || token == "" {
		return "", ErrGitTokenBox
	}
	return token, nil
}

// DeleteGitToken forgets the person's token for a platform.
func (s *Service) DeleteGitToken(ctx context.Context, userID, platform string) error {
	if !s.extensions() {
		return ErrUnavailable
	}
	result, err := s.db.ExecContext(ctx, `DELETE FROM ai_git_tokens WHERE user_id=? AND platform=?`, userID, strings.ToLower(strings.TrimSpace(platform)))
	if err != nil {
		return err
	}
	if count, _ := result.RowsAffected(); count == 0 {
		return ErrGitTokenMissing
	}
	return nil
}

// tokenHint is the last four characters of a token, for telling tokens apart.
func tokenHint(token string) string {
	if len(token) <= 8 {
		return "••••"
	}
	return "••••" + token[len(token)-4:]
}
