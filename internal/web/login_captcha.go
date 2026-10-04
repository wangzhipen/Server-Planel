package web

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"image"
	"image/color"
	"image/draw"
	"image/png"
	"math/big"
	"strings"
	"sync"
	"time"
)

const (
	loginCaptchaTTL           = 5 * time.Minute
	loginCaptchaWindow        = 10 * time.Minute
	loginCaptchaIssueLimit    = 20
	loginCaptchaAttemptLimit  = 15
	loginCaptchaMaxChallenges = 20000
	loginCaptchaMaxClients    = 20000
)

var (
	errLoginCaptchaInvalid     = errors.New("login captcha is invalid")
	errLoginCaptchaLimited     = errors.New("login captcha rate limit exceeded")
	errLoginCaptchaUnavailable = errors.New("login captcha is unavailable")
)

// LoginCaptchaService is the pre-authentication challenge boundary used by the
// browser form. It is separate from V8 business APIs and never returns answers.
type LoginCaptchaService interface {
	Issue(client string) (LoginCaptchaChallenge, error)
	Image(client, id string) ([]byte, error)
	Verify(client, id, answer string) error
}

type LoginCaptchaChallenge struct {
	ID string
}

type captchaWindow struct {
	started time.Time
	count   int
}

type loginCaptchaEntry struct {
	client    string
	expiresAt time.Time
	answerMAC [sha256.Size]byte
	image     []byte
}

type loginCaptchaManager struct {
	mu         sync.Mutex
	cleanup    sync.Once
	challenges map[string]loginCaptchaEntry
	issues     map[string]captchaWindow
	attempts   map[string]captchaWindow
	secret     []byte
	now        func() time.Time
	answer     func() (string, error)
}

func newSecureLoginCaptchaManager() (*loginCaptchaManager, error) {
	secret := make([]byte, 32)
	if _, err := rand.Read(secret); err != nil {
		return nil, errLoginCaptchaUnavailable
	}
	return newLoginCaptchaManager(time.Now, randomCaptchaAnswer, secret)
}

func newLoginCaptchaManager(now func() time.Time, answer func() (string, error), secret []byte) (*loginCaptchaManager, error) {
	if now == nil || answer == nil || len(secret) < 32 {
		return nil, errLoginCaptchaUnavailable
	}
	return &loginCaptchaManager{
		challenges: make(map[string]loginCaptchaEntry),
		issues:     make(map[string]captchaWindow),
		attempts:   make(map[string]captchaWindow),
		secret:     append([]byte(nil), secret...),
		now:        now,
		answer:     answer,
	}, nil
}

const loginCaptchaAlphabet = "ABCDEFGHJKLMNPQRSTUVWXYZ"

func randomCaptchaAnswer() (string, error) {
	var answer strings.Builder
	answer.Grow(5)
	for range 5 {
		index, err := rand.Int(rand.Reader, big.NewInt(int64(len(loginCaptchaAlphabet))))
		if err != nil {
			return "", errLoginCaptchaUnavailable
		}
		answer.WriteByte(loginCaptchaAlphabet[index.Int64()])
	}
	return answer.String(), nil
}

func (m *loginCaptchaManager) Issue(client string) (LoginCaptchaChallenge, error) {
	if m == nil || len(client) == 0 || len(client) > 64 {
		return LoginCaptchaChallenge{}, errLoginCaptchaUnavailable
	}
	now := m.now()
	m.mu.Lock()
	m.cleanupLocked(now)
	if err := takeCaptchaWindow(m.issues, client, now, loginCaptchaIssueLimit); err != nil {
		m.mu.Unlock()
		return LoginCaptchaChallenge{}, err
	}
	if len(m.challenges) >= loginCaptchaMaxChallenges {
		m.mu.Unlock()
		return LoginCaptchaChallenge{}, errLoginCaptchaLimited
	}
	m.mu.Unlock()

	answer, err := m.answer()
	answer = strings.ToUpper(strings.TrimSpace(answer))
	if err != nil || len(answer) != 5 {
		return LoginCaptchaChallenge{}, errLoginCaptchaUnavailable
	}
	idBytes := make([]byte, 24)
	if _, err := rand.Read(idBytes); err != nil {
		return LoginCaptchaChallenge{}, errLoginCaptchaUnavailable
	}
	id := hex.EncodeToString(idBytes)
	imageBytes, err := renderLoginCaptcha(answer)
	if err != nil {
		return LoginCaptchaChallenge{}, errLoginCaptchaUnavailable
	}
	entry := loginCaptchaEntry{client: client, expiresAt: now.Add(loginCaptchaTTL), image: imageBytes}
	entry.answerMAC = m.answerMAC(id, answer)

	m.mu.Lock()
	defer m.mu.Unlock()
	m.cleanupLocked(now)
	if len(m.challenges) >= loginCaptchaMaxChallenges {
		return LoginCaptchaChallenge{}, errLoginCaptchaLimited
	}
	m.challenges[id] = entry
	return LoginCaptchaChallenge{ID: id}, nil
}

func (m *loginCaptchaManager) StartCleanup(ctx context.Context) {
	if m == nil || ctx == nil {
		return
	}
	m.cleanup.Do(func() {
		go func() {
			ticker := time.NewTicker(time.Minute)
			defer ticker.Stop()
			for {
				select {
				case <-ctx.Done():
					return
				case <-ticker.C:
					m.mu.Lock()
					m.cleanupLocked(m.now())
					m.mu.Unlock()
				}
			}
		}()
	})
}

func (m *loginCaptchaManager) Image(client, id string) ([]byte, error) {
	if m == nil || client == "" || id == "" {
		return nil, errLoginCaptchaInvalid
	}
	now := m.now()
	m.mu.Lock()
	defer m.mu.Unlock()
	m.cleanupChallengesLocked(now)
	entry, ok := m.challenges[id]
	if !ok || entry.client != client || !now.Before(entry.expiresAt) {
		delete(m.challenges, id)
		return nil, errLoginCaptchaInvalid
	}
	return append([]byte(nil), entry.image...), nil
}

func (m *loginCaptchaManager) Verify(client, id, answer string) error {
	if m == nil || client == "" {
		return errLoginCaptchaInvalid
	}
	now := m.now()
	m.mu.Lock()
	defer m.mu.Unlock()
	m.cleanupLocked(now)
	limitErr := takeCaptchaWindow(m.attempts, client, now, loginCaptchaAttemptLimit)
	entry, ok := m.challenges[id]
	if ok && entry.client == client {
		// Every submitted answer consumes its matching challenge, whether correct
		// or not. The map delete under this lock is the single-use atomic boundary.
		delete(m.challenges, id)
	}
	if limitErr != nil {
		return limitErr
	}
	if !ok || entry.client != client || !now.Before(entry.expiresAt) || id == "" {
		return errLoginCaptchaInvalid
	}
	answer = strings.ToUpper(strings.TrimSpace(answer))
	provided := m.answerMAC(id, answer)
	if !hmac.Equal(entry.answerMAC[:], provided[:]) {
		return errLoginCaptchaInvalid
	}
	return nil
}

func (m *loginCaptchaManager) answerMAC(id, answer string) [sha256.Size]byte {
	mac := hmac.New(sha256.New, m.secret)
	_, _ = mac.Write([]byte(id))
	_, _ = mac.Write([]byte{0})
	_, _ = mac.Write([]byte(answer))
	var digest [sha256.Size]byte
	copy(digest[:], mac.Sum(nil))
	return digest
}

func (m *loginCaptchaManager) cleanupLocked(now time.Time) {
	m.cleanupChallengesLocked(now)
	cleanupCaptchaWindows(m.issues, now)
	cleanupCaptchaWindows(m.attempts, now)
}

func (m *loginCaptchaManager) cleanupChallengesLocked(now time.Time) {
	for id, entry := range m.challenges {
		if !now.Before(entry.expiresAt) {
			delete(m.challenges, id)
		}
	}
}

func cleanupCaptchaWindows(windows map[string]captchaWindow, now time.Time) {
	for key, window := range windows {
		if !now.Before(window.started.Add(loginCaptchaWindow)) {
			delete(windows, key)
		}
	}
}

func takeCaptchaWindow(windows map[string]captchaWindow, key string, now time.Time, limit int) error {
	window, ok := windows[key]
	if !ok {
		if len(windows) >= loginCaptchaMaxClients {
			return errLoginCaptchaLimited
		}
		window = captchaWindow{started: now}
	}
	if !now.Before(window.started.Add(loginCaptchaWindow)) {
		window = captchaWindow{started: now}
	}
	if window.count >= limit {
		windows[key] = window
		return errLoginCaptchaLimited
	}
	window.count++
	windows[key] = window
	return nil
}

var captchaGlyphs = map[rune][7]string{
	'A': {"01110", "10001", "10001", "11111", "10001", "10001", "10001"},
	'B': {"11110", "10001", "10001", "11110", "10001", "10001", "11110"},
	'C': {"01111", "10000", "10000", "10000", "10000", "10000", "01111"},
	'D': {"11110", "10001", "10001", "10001", "10001", "10001", "11110"},
	'E': {"11111", "10000", "10000", "11110", "10000", "10000", "11111"},
	'F': {"11111", "10000", "10000", "11110", "10000", "10000", "10000"},
	'G': {"01111", "10000", "10000", "10111", "10001", "10001", "01111"},
	'H': {"10001", "10001", "10001", "11111", "10001", "10001", "10001"},
	'J': {"00111", "00010", "00010", "00010", "10010", "10010", "01100"},
	'K': {"10001", "10010", "10100", "11000", "10100", "10010", "10001"},
	'L': {"10000", "10000", "10000", "10000", "10000", "10000", "11111"},
	'M': {"10001", "11011", "10101", "10101", "10001", "10001", "10001"},
	'N': {"10001", "11001", "10101", "10011", "10001", "10001", "10001"},
	'P': {"11110", "10001", "10001", "11110", "10000", "10000", "10000"},
	'Q': {"01110", "10001", "10001", "10001", "10101", "10010", "01101"},
	'R': {"11110", "10001", "10001", "11110", "10100", "10010", "10001"},
	'S': {"01111", "10000", "10000", "01110", "00001", "00001", "11110"},
	'T': {"11111", "00100", "00100", "00100", "00100", "00100", "00100"},
	'U': {"10001", "10001", "10001", "10001", "10001", "10001", "01110"},
	'V': {"10001", "10001", "10001", "10001", "10001", "01010", "00100"},
	'W': {"10001", "10001", "10001", "10101", "10101", "10101", "01010"},
	'X': {"10001", "10001", "01010", "00100", "01010", "10001", "10001"},
	'Y': {"10001", "10001", "01010", "00100", "00100", "00100", "00100"},
	'Z': {"11111", "00001", "00010", "00100", "01000", "10000", "11111"},
}

func renderLoginCaptcha(answer string) ([]byte, error) {
	const (
		width  = 260
		height = 76
		scale  = 5
	)
	canvas := image.NewRGBA(image.Rect(0, 0, width, height))
	draw.Draw(canvas, canvas.Bounds(), &image.Uniform{C: color.RGBA{R: 247, G: 249, B: 253, A: 255}}, image.Point{}, draw.Src)
	for x := 0; x < width; x++ {
		canvas.SetRGBA(x, 0, color.RGBA{R: 205, G: 215, B: 232, A: 255})
		canvas.SetRGBA(x, height-1, color.RGBA{R: 205, G: 215, B: 232, A: 255})
	}
	for y := 0; y < height; y++ {
		canvas.SetRGBA(0, y, color.RGBA{R: 205, G: 215, B: 232, A: 255})
		canvas.SetRGBA(width-1, y, color.RGBA{R: 205, G: 215, B: 232, A: 255})
	}
	// Low-contrast strokes sit behind the expression so the challenge stays
	// readable with no external font or image resources.
	for _, line := range [][4]int{{12, 58, 55, 11}, {209, 12, 248, 55}, {74, 65, 151, 9}} {
		drawCaptchaLine(canvas, line[0], line[1], line[2], line[3], color.RGBA{R: 221, G: 227, B: 237, A: 255})
	}
	expression := strings.ToUpper(answer)
	charWidth := 6 * scale
	x := (width - len(expression)*charWidth) / 2
	colors := []color.RGBA{{R: 27, G: 58, B: 112, A: 255}, {R: 36, G: 76, B: 139, A: 255}, {R: 22, G: 48, B: 96, A: 255}}
	for index, char := range expression {
		glyph, ok := captchaGlyphs[char]
		if !ok {
			return nil, errLoginCaptchaUnavailable
		}
		colorValue := colors[index%len(colors)]
		for row, bits := range glyph {
			for column, bit := range bits {
				if bit != '1' {
					continue
				}
				rect := image.Rect(x+column*scale, 18+row*scale, x+(column+1)*scale, 18+(row+1)*scale)
				draw.Draw(canvas, rect, &image.Uniform{C: colorValue}, image.Point{}, draw.Src)
			}
		}
		x += charWidth
	}
	var output strings.Builder
	if err := png.Encode(&output, canvas); err != nil {
		return nil, errLoginCaptchaUnavailable
	}
	return []byte(output.String()), nil
}

func drawCaptchaLine(canvas *image.RGBA, x0, y0, x1, y1 int, ink color.RGBA) {
	dx, sx := absInt(x1-x0), -1
	if x0 < x1 {
		sx = 1
	}
	dy, sy := -absInt(y1-y0), -1
	if y0 < y1 {
		sy = 1
	}
	err := dx + dy
	for {
		if image.Pt(x0, y0).In(canvas.Bounds()) {
			canvas.SetRGBA(x0, y0, ink)
		}
		if x0 == x1 && y0 == y1 {
			break
		}
		twice := 2 * err
		if twice >= dy {
			err += dy
			x0 += sx
		}
		if twice <= dx {
			err += dx
			y0 += sy
		}
	}
}

func absInt(value int) int {
	if value < 0 {
		return -value
	}
	return value
}
