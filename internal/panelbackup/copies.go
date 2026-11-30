package panelbackup

import (
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"
)

// Copies on people's computers. The Windows client downloads the newest
// bundle every day, encrypted with a recovery code this panel never keeps,
// proves it opens and tells the panel. The panel only remembers what it was
// told: it alerts when a computer stops doing so.

const (
	copiesKey = "panel.computerCopies"
	maxCopies = 16
	// CopyStale is how long a computer may go without a new copy.
	CopyStale = 3 * 24 * time.Hour
)

var (
	ErrCopy   = errors.New("电脑备份的信息不正确")
	ErrNoCopy = errors.New("这台电脑没有登记，或已在面板上移除")
	copyID    = regexp.MustCompile(`^[a-z0-9-]{6,64}$`)
	shaFormat = regexp.MustCompile(`^[0-9a-f]{64}$`)
	// The client's recovery codes: 125 random bits, so a plain hash of one
	// gives nothing away.
	codeFormat = regexp.MustCompile(`^([A-HJKMNP-Z0-9]{5}-){4}[A-HJKMNP-Z0-9]{5}$`)
)

// CopyDrill is a restore of a copy into a throwaway machine on the computer.
type CopyDrill struct {
	OK      bool      `json:"ok"`
	At      time.Time `json:"at"`
	File    string    `json:"file"`
	Message string    `json:"message,omitempty"`
	Tables  int       `json:"tables,omitempty"`
}

// ComputerCopy is what one computer keeps of this panel.
type ComputerCopy struct {
	ID       string     `json:"id"`
	Computer string     `json:"computer"`
	User     string     `json:"user"`
	Name     string     `json:"name"` // newest bundle there; empty before the first
	SHA256   string     `json:"sha256,omitempty"`
	Size     int64      `json:"size"`
	Kept     int        `json:"kept"`
	Since    time.Time  `json:"since"`
	At       time.Time  `json:"at,omitzero"`       // when the newest copy was stored and checked
	SeenAt   time.Time  `json:"seenAt,omitzero"`   // when the computer last spoke
	Problem  string     `json:"problem,omitempty"` // why the last attempt failed
	Drill    *CopyDrill `json:"drill,omitempty"`
	// CodeHash is the SHA-256 of the computer's recovery code. Downloads for
	// the computer are only ever encrypted with that code: taking over the
	// session does not give a backup someone else can open.
	CodeHash string `json:"codeHash,omitempty"`
}

// Stale reports whether the computer has gone too long without a new copy.
func (c ComputerCopy) Stale(now time.Time) bool {
	last := c.At
	if last.IsZero() {
		last = c.Since
	}
	return now.Sub(last) > CopyStale
}

// KV is the settings store.
type KV interface {
	Get(context.Context, string) (string, bool, error)
	SetMany(context.Context, map[string]string) error
}

// Copies keeps the list in the settings. One per process.
type Copies struct {
	KV  KV
	Now func() time.Time
	mu  sync.Mutex
}

func (c *Copies) now() time.Time {
	if c.Now != nil {
		return c.Now().UTC()
	}
	return time.Now().UTC()
}

func (c *Copies) load(ctx context.Context) (map[string]ComputerCopy, error) {
	found := map[string]ComputerCopy{}
	if c == nil || c.KV == nil {
		return found, nil
	}
	raw, ok, err := c.KV.Get(ctx, copiesKey)
	if err != nil || !ok || raw == "" {
		return found, err
	}
	err = json.Unmarshal([]byte(raw), &found)
	return found, err
}

func (c *Copies) save(ctx context.Context, all map[string]ComputerCopy) error {
	raw, err := json.Marshal(all)
	if err != nil {
		return err
	}
	return c.KV.SetMany(ctx, map[string]string{copiesKey: string(raw)})
}

// List returns the computers, by name.
func (c *Copies) List(ctx context.Context) ([]ComputerCopy, error) {
	all, err := c.load(ctx)
	if err != nil {
		return nil, err
	}
	list := []ComputerCopy{}
	for _, item := range all {
		list = append(list, item)
	}
	sort.Slice(list, func(i, j int) bool { return list[i].Computer+list[i].ID < list[j].Computer+list[j].ID })
	return list, nil
}

func cleanText(text string, limit int) string {
	text = strings.Join(strings.FieldsFunc(text, func(r rune) bool { return r < ' ' || r == 127 }), " ")
	if runes := []rune(text); len(runes) > limit {
		text = string(runes[:limit])
	}
	return strings.TrimSpace(text)
}

// Enroll expects copies from a computer. The route asks the administrator to
// prove it is them, once; the daily downloads then need the recovery code.
func (c *Copies) Enroll(ctx context.Context, in ComputerCopy) (ComputerCopy, error) {
	if c == nil || c.KV == nil || !copyID.MatchString(in.ID) || !shaFormat.MatchString(in.CodeHash) {
		return ComputerCopy{}, ErrCopy
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	all, err := c.load(ctx)
	if err != nil {
		return ComputerCopy{}, err
	}
	item, known := all[in.ID]
	if !known || item.CodeHash != in.CodeHash {
		if !known && len(all) >= maxCopies {
			return ComputerCopy{}, ErrCopy
		}
		item = ComputerCopy{ID: in.ID, Since: c.now(), SeenAt: c.now(), CodeHash: in.CodeHash}
	}
	item.Computer, item.User = cleanText(in.Computer, 64), in.User
	all[in.ID] = item
	return item, c.save(ctx, all)
}

// Allows reports whether code is the recovery code the computer enrolled.
func (c *Copies) Allows(ctx context.Context, id, code string) error {
	all, err := c.load(ctx)
	if err != nil {
		return err
	}
	item, known := all[id]
	if !known {
		return ErrNoCopy
	}
	sum := sha256.Sum256([]byte(code))
	if !codeFormat.MatchString(code) || subtle.ConstantTimeCompare([]byte(hex.EncodeToString(sum[:])), []byte(item.CodeHash)) != 1 {
		return ErrCopy
	}
	return nil
}

// Report records what a computer says. A new copy counts only when it is
// byte for byte a bundle this panel made (stored gives the bundle's digest).
func (c *Copies) Report(ctx context.Context, in ComputerCopy, stored func(name string) string) (ComputerCopy, error) {
	if c == nil || c.KV == nil || in.Kept < 0 || in.Size < 0 {
		return ComputerCopy{}, ErrCopy
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	all, err := c.load(ctx)
	if err != nil {
		return ComputerCopy{}, err
	}
	now := c.now()
	item, known := all[in.ID]
	if !known {
		return ComputerCopy{}, ErrNoCopy
	}
	item.Computer, item.User, item.Kept, item.SeenAt = cleanText(in.Computer, 64), in.User, in.Kept, now
	item.Problem = cleanText(in.Problem, 300)
	if in.Kept == 0 {
		// Nothing stored yet, or every copy there is gone or damaged.
		item.Name, item.SHA256, item.Size, item.At = "", "", 0, time.Time{}
	} else if in.Name > item.Name {
		// Names carry their time; a repeated report keeps the old moment.
		if !bundleName.MatchString(in.Name) || !shaFormat.MatchString(in.SHA256) {
			return ComputerCopy{}, ErrCopy
		}
		if want := stored(in.Name); want != in.SHA256 {
			return ComputerCopy{}, ErrCopy
		}
		item.Name, item.SHA256, item.Size, item.At = in.Name, in.SHA256, in.Size, now
	}
	if in.Drill != nil {
		drill := *in.Drill
		drill.At, drill.File, drill.Message = now, cleanText(drill.File, 80), cleanText(drill.Message, 300)
		item.Drill = &drill
	}
	all[in.ID] = item
	return item, c.save(ctx, all)
}

// Remove forgets a computer; its files stay where they are.
func (c *Copies) Remove(ctx context.Context, id string) (ComputerCopy, bool, error) {
	if c == nil || c.KV == nil {
		return ComputerCopy{}, false, nil
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	all, err := c.load(ctx)
	if err != nil {
		return ComputerCopy{}, false, err
	}
	item, known := all[id]
	if !known {
		return ComputerCopy{}, false, nil
	}
	delete(all, id)
	return item, true, c.save(ctx, all)
}

// Covered reports whether some computer holds a recent copy.
func (c *Copies) Covered(ctx context.Context) bool {
	all, err := c.load(ctx)
	if err != nil {
		return false
	}
	for _, item := range all {
		if item.Name != "" && !item.Stale(c.now()) {
			return true
		}
	}
	return false
}
