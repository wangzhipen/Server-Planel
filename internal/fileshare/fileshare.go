// Package fileshare keeps time-limited links to files on hosts. A link is
// an unguessable token; the panel streams the file from the host when it is
// opened, so nothing is copied to the panel.
package fileshare

import (
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"path"
	"regexp"
	"strconv"
	"strings"
	"time"
)

var ErrInvalid = errors.New("invalid file share")

// Problem is a mistake the operator can fix.
type Problem string

func (p Problem) Error() string { return string(p) }
func (p Problem) Unwrap() error { return ErrInvalid }

// Share is one link.
type Share struct {
	Token        string `json:"token"`
	HostID       string `json:"hostId"`
	Path         string `json:"path"`
	Name         string `json:"name"`
	Size         int64  `json:"size"`
	CreatedBy    string `json:"createdBy"`
	CreatedAt    string `json:"createdAt"`
	ExpiresAt    string `json:"expiresAt"`
	MaxDownloads int    `json:"maxDownloads,omitempty"`
	Downloads    int    `json:"downloads"`
	CodeHash     string `json:"codeHash,omitempty"`
	HasCode      bool   `json:"hasCode"`
	// Visits are the latest downloads and refused attempts, newest first.
	Visits []Visit `json:"visits,omitempty"`
}

// Visit is one use of a link: who (address and browser) and what happened.
type Visit struct {
	At     string `json:"at"`
	IP     string `json:"ip"`
	Agent  string `json:"agent,omitempty"`
	Result string `json:"result"` // downloaded, wrong_code, locked
}

// MaxVisits is how many visits a link keeps.
const MaxVisits = 20

// AddVisit puts a visit first and keeps the latest MaxVisits.
func (s *Share) AddVisit(ip, agent, result string, now time.Time) {
	if len(agent) > 120 {
		agent = agent[:120]
	}
	visit := Visit{At: now.UTC().Format(time.RFC3339), IP: ip, Agent: strings.ToValidUTF8(agent, ""), Result: result}
	s.Visits = append([]Visit{visit}, s.Visits...)
	if len(s.Visits) > MaxVisits {
		s.Visits = s.Visits[:MaxVisits]
	}
}

const (
	MaxShares = 200
	// ChunkBytes is read per host command: its base64 stays under the
	// host channel's 256 KB output limit.
	ChunkBytes = 144 << 10
)

var (
	tokenShape = regexp.MustCompile(`^[a-f0-9]{32}$`)
	codeShape  = regexp.MustCompile(`^[A-Za-z0-9]{4,16}$`)
)

// ValidToken says whether a token is shaped like one.
func ValidToken(token string) bool { return tokenShape.MatchString(token) }

// New makes a share of a file on a host for hours (1 hour to 30 days).
func New(hostID, filePath string, size int64, hours, maxDownloads int, code, user string, now time.Time) (Share, error) {
	clean := path.Clean(filePath)
	switch {
	case hostID == "":
		return Share{}, Problem("请选择主机")
	case !strings.HasPrefix(filePath, "/") || clean != filePath || strings.ContainsAny(filePath, "\x00\n\r"):
		return Share{}, Problem("文件路径不正确")
	case hours < 1 || hours > 24*30:
		return Share{}, Problem("有效期需在 1 小时到 30 天之间")
	case maxDownloads < 0 || maxDownloads > 10000:
		return Share{}, Problem("下载次数上限不正确")
	case code != "" && !codeShape.MatchString(code):
		return Share{}, Problem("提取码需为 4–16 位字母或数字")
	}
	raw := make([]byte, 16)
	if _, err := rand.Read(raw); err != nil {
		return Share{}, err
	}
	share := Share{Token: hex.EncodeToString(raw), HostID: hostID, Path: filePath, Name: path.Base(filePath), Size: size, CreatedBy: user, CreatedAt: now.UTC().Format(time.RFC3339), ExpiresAt: now.Add(time.Duration(hours) * time.Hour).UTC().Format(time.RFC3339), MaxDownloads: maxDownloads}
	if code != "" {
		share.CodeHash, share.HasCode = hashCode(share.Token, code), true
	}
	return share, nil
}

func hashCode(token, code string) string {
	sum := sha256.Sum256([]byte("server-panel-share:" + token + ":" + strings.ToLower(code)))
	return hex.EncodeToString(sum[:])
}

// CodeMatches checks an access code; a share without one takes any.
func (s Share) CodeMatches(code string) bool {
	if s.CodeHash == "" {
		return true
	}
	return subtle.ConstantTimeCompare([]byte(hashCode(s.Token, code)), []byte(s.CodeHash)) == 1
}

// Usable says why a share cannot be downloaded now, or "".
func (s Share) Usable(now time.Time) string {
	expires, err := time.Parse(time.RFC3339, s.ExpiresAt)
	if err != nil || !now.Before(expires) {
		return "expired"
	}
	if s.MaxDownloads > 0 && s.Downloads >= s.MaxDownloads {
		return "used"
	}
	return ""
}

// Prune drops shares that ended more than a day ago.
func Prune(shares []Share, now time.Time) []Share {
	kept := []Share{}
	for _, share := range shares {
		expires, err := time.Parse(time.RFC3339, share.ExpiresAt)
		if err == nil && now.Sub(expires) < 24*time.Hour {
			kept = append(kept, share)
		}
	}
	return kept
}

func quote(value string) string { return "'" + strings.ReplaceAll(value, "'", `'\''`) + "'" }

// StatScript prints "__FILE__ <size>" for a regular readable file.
func StatScript(filePath string) string {
	return "F=" + quote(filePath) + "; [ -f \"$F\" ] && [ -r \"$F\" ] || { echo __NOFILE__; exit 0; }; echo \"__FILE__ $(stat -c %s -- \"$F\" 2>/dev/null || wc -c < \"$F\")\""
}

// ParseStat reads StatScript's output.
func ParseStat(output string) (int64, error) {
	for _, line := range strings.Split(output, "\n") {
		if value, ok := strings.CutPrefix(strings.TrimSpace(line), "__FILE__ "); ok {
			size, err := strconv.ParseInt(strings.TrimSpace(value), 10, 64)
			if err == nil && size >= 0 {
				return size, nil
			}
		}
	}
	return 0, Problem("文件不存在、不是普通文件或没有读取权限")
}

// ChunkScript prints chunk index of the file as base64.
func ChunkScript(filePath string, index int64) string {
	return fmt.Sprintf("dd if=%s bs=%d skip=%d count=1 2>/dev/null | base64 | tr -d '\\n'; echo; echo __END__", quote(filePath), ChunkBytes, index)
}

// ParseChunk decodes ChunkScript's output.
func ParseChunk(output string) ([]byte, error) {
	body, found := strings.CutSuffix(strings.TrimRight(output, "\r\n"), "__END__")
	if !found {
		return nil, errors.New("host answered without the end marker")
	}
	return base64.StdEncoding.DecodeString(strings.TrimSpace(body))
}
