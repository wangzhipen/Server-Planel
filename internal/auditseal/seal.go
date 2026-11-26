// Package auditseal seals the audit records every day (log audit design
// LA5): shortly after midnight it writes down the head of the panel's audit
// chain, the head of every host's chain and the SHA-256 of every operational
// log segment of the day before, signs that record with the panel key and
// copies it to the offsite backup targets. Rewriting the database or a chain
// afterwards no longer matches the copy kept elsewhere.
package auditseal

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/oplog"
)

// Format names the seal file format.
const Format = "server-panel-seal/1"

// Head is the newest link of a chain when the seal was made.
type Head struct {
	HostID string `json:"hostId,omitempty"`
	Seq    int64  `json:"seq"`
	Hash   string `json:"hash"`
}

// Record is what a seal says.
type Record struct {
	Format   string                `json:"format"`
	Day      string                `json:"day"`
	From     time.Time             `json:"from"`
	To       time.Time             `json:"to"`
	SealedAt time.Time             `json:"sealedAt"`
	Panel    Head                  `json:"panel"`
	Hosts    []Head                `json:"hosts"`
	Segments []oplog.SegmentDigest `json:"segments"`
	// OpenSegments were still being written and go into a later seal.
	OpenSegments int `json:"openSegments,omitempty"`
	// Previous is the digest of the seal before, so seals form a chain too.
	Previous string `json:"previous"`
}

// Envelope is the seal file: the record and its signature.
type Envelope struct {
	Seal      json.RawMessage `json:"seal"`
	Signature string          `json:"signature"`
}

// Copy is where a seal was copied to.
type Copy struct {
	TargetID   string    `json:"targetId"`
	TargetName string    `json:"targetName"`
	At         time.Time `json:"at,omitempty"`
	Error      string    `json:"error,omitempty"`
}

// Seal is one stored seal.
type Seal struct {
	Day      string    `json:"day"`
	SealedAt time.Time `json:"sealedAt"`
	Digest   string    `json:"digest"`
	Hosts    int       `json:"hosts"`
	Segments int       `json:"segments"`
	PanelSeq int64     `json:"panelSeq"`
	Copies   []Copy    `json:"copies"`
	// Envelope is the signed file (not listed).
	Envelope []byte `json:"-"`
}

// Copied says whether a seal reached at least one offsite target.
func (s Seal) Copied() bool {
	for _, item := range s.Copies {
		if item.Error == "" && !item.At.IsZero() {
			return true
		}
	}
	return false
}

// Target is an offsite target.
type Target struct{ ID, Name string }

// Remote reaches the offsite backup targets.
type Remote interface {
	Targets(ctx context.Context) ([]Target, error)
	Put(ctx context.Context, targetID, name string, data io.Reader) error
	Get(ctx context.Context, targetID, name string) (io.ReadCloser, error)
}

// Sealer makes, keeps, copies and checks seals.
type Sealer struct {
	DB       *sql.DB
	Key      []byte
	Now      func() time.Time
	Location *time.Location
	// PanelHead/PanelHashAt read the panel's audit chain.
	PanelHead   func(ctx context.Context) (int64, string, error)
	PanelHashAt func(ctx context.Context, seq int64) (string, bool, error)
	// Hosts lists hosts with a chain; HostHead/HostHashAt read them.
	Hosts      func(ctx context.Context) ([]string, error)
	HostHead   func(ctx context.Context, hostID string) (int64, string, error)
	HostHashAt func(ctx context.Context, hostID string, seq int64) (string, bool, error)
	// Digests hashes the day's closed segments; Digest one segment now.
	Digests func(ctx context.Context, from, to time.Time) ([]oplog.SegmentDigest, int, error)
	Digest  func(ctx context.Context, id string) (string, bool, error)
	Remote  Remote
	// Events, when set and Config.PushEvents is on, writes the day's audit
	// events (JSON lines) so they are copied offsite with the seal.
	Events func(ctx context.Context, from, to time.Time, w io.Writer) error
	// PushEvents reads whether the full events go offsite too.
	PushEvents func(ctx context.Context) bool
	// Failed hears about a seal no target took, or a check that failed.
	Failed func(ctx context.Context, title, text string)

	mu    sync.Mutex
	ready bool
}

var schema = []string{
	`CREATE TABLE IF NOT EXISTS audit_seals (day TEXT PRIMARY KEY, sealed_at TEXT NOT NULL, digest TEXT NOT NULL, envelope TEXT NOT NULL, hosts INTEGER NOT NULL DEFAULT 0, segments INTEGER NOT NULL DEFAULT 0, panel_seq BIGINT NOT NULL DEFAULT 0, copies TEXT NOT NULL DEFAULT '[]')`,
	`CREATE TABLE IF NOT EXISTS audit_seal_state (id INTEGER PRIMARY KEY, value TEXT NOT NULL)`,
}

var (
	ErrNotFound    = errors.New("seal not found")
	ErrUnavailable = errors.New("seals are unavailable")
)

const stampLayout = "2006-01-02T15:04:05.000000000Z"

func stamp(at time.Time) string { return at.UTC().Format(stampLayout) }

func parseStamp(text string) time.Time {
	at, _ := time.Parse(stampLayout, text)
	return at
}

func (s *Sealer) now() time.Time {
	if s.Now != nil {
		return s.Now()
	}
	return time.Now()
}

func (s *Sealer) location() *time.Location {
	if s.Location != nil {
		return s.Location
	}
	return time.Local
}

func (s *Sealer) ensure(ctx context.Context) error {
	if s == nil || s.DB == nil {
		return ErrUnavailable
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.ready {
		return nil
	}
	for _, statement := range schema {
		if _, err := s.DB.ExecContext(ctx, statement); err != nil {
			return err
		}
	}
	s.ready = true
	return nil
}

// Sign is the hex HMAC-SHA256 of data under the panel key.
func Sign(key, data []byte) string {
	mac := hmac.New(sha256.New, key)
	mac.Write(data)
	return hex.EncodeToString(mac.Sum(nil))
}

func digest(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

// DayRange is the local day a seal covers.
func (s *Sealer) DayRange(day string) (time.Time, time.Time, error) {
	from, err := time.ParseInLocation("2006-01-02", day, s.location())
	if err != nil {
		return time.Time{}, time.Time{}, fmt.Errorf("%w: day must look like 2026-11-17", ErrNotFound)
	}
	return from, from.AddDate(0, 0, 1), nil
}

// ObjectName is where a seal is kept at a target.
func ObjectName(day string) string { return "audit-seals/" + day + ".json" }

// EventsName is where a day's full events are kept at a target.
func EventsName(day string) string { return "audit-seals/" + day + "-events.jsonl" }

const sealColumns = `day, sealed_at, digest, envelope, hosts, segments, panel_seq, copies`

func scanSeal(row interface{ Scan(...any) error }) (Seal, error) {
	var item Seal
	var sealed, envelope, copies string
	if err := row.Scan(&item.Day, &sealed, &item.Digest, &envelope, &item.Hosts, &item.Segments, &item.PanelSeq, &copies); err != nil {
		return item, err
	}
	item.SealedAt, item.Envelope = parseStamp(sealed), []byte(envelope)
	item.Copies = []Copy{}
	_ = json.Unmarshal([]byte(copies), &item.Copies)
	return item, nil
}

// Get returns one seal.
func (s *Sealer) Get(ctx context.Context, day string) (Seal, error) {
	if err := s.ensure(ctx); err != nil {
		return Seal{}, err
	}
	item, err := scanSeal(s.DB.QueryRowContext(ctx, `SELECT `+sealColumns+` FROM audit_seals WHERE day = ?`, day))
	if errors.Is(err, sql.ErrNoRows) {
		return Seal{}, ErrNotFound
	}
	return item, err
}

// List returns the newest seals first.
func (s *Sealer) List(ctx context.Context, limit int) ([]Seal, error) {
	if err := s.ensure(ctx); err != nil {
		return nil, err
	}
	if limit <= 0 || limit > 400 {
		limit = 60
	}
	rows, err := s.DB.QueryContext(ctx, `SELECT `+sealColumns+` FROM audit_seals ORDER BY day DESC LIMIT ?`, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Seal{}
	for rows.Next() {
		item, err := scanSeal(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, item)
	}
	return out, rows.Err()
}

func (s *Sealer) previous(ctx context.Context, day string) (string, error) {
	var value string
	err := s.DB.QueryRowContext(ctx, `SELECT digest FROM audit_seals WHERE day < ? ORDER BY day DESC LIMIT 1`, day).Scan(&value)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	return value, err
}

// Seal makes the seal of a finished day (once; a day already sealed is
// returned as it is) and copies it offsite.
func (s *Sealer) Seal(ctx context.Context, day string) (Seal, error) {
	if err := s.ensure(ctx); err != nil {
		return Seal{}, err
	}
	if existing, err := s.Get(ctx, day); err == nil {
		return existing, nil
	}
	from, to, err := s.DayRange(day)
	if err != nil {
		return Seal{}, err
	}
	if !s.now().After(to) {
		return Seal{}, fmt.Errorf("%w: %s is not over yet", ErrNotFound, day)
	}
	if len(s.Key) == 0 {
		return Seal{}, fmt.Errorf("%w: the panel key is not set", ErrUnavailable)
	}
	record := Record{Format: Format, Day: day, From: from.UTC(), To: to.UTC(), SealedAt: s.now().UTC(), Hosts: []Head{}, Segments: []oplog.SegmentDigest{}}
	if s.PanelHead != nil {
		if record.Panel.Seq, record.Panel.Hash, err = s.PanelHead(ctx); err != nil {
			return Seal{}, err
		}
	}
	if s.Hosts != nil && s.HostHead != nil {
		hosts, err := s.Hosts(ctx)
		if err != nil {
			return Seal{}, err
		}
		sort.Strings(hosts)
		for _, hostID := range hosts {
			seq, hash, err := s.HostHead(ctx, hostID)
			if err != nil {
				return Seal{}, err
			}
			record.Hosts = append(record.Hosts, Head{HostID: hostID, Seq: seq, Hash: hash})
		}
	}
	if s.Digests != nil {
		if record.Segments, record.OpenSegments, err = s.Digests(ctx, from, to); err != nil {
			return Seal{}, err
		}
	}
	if record.Previous, err = s.previous(ctx, day); err != nil {
		return Seal{}, err
	}
	body, err := json.Marshal(record)
	if err != nil {
		return Seal{}, err
	}
	envelope, err := json.Marshal(Envelope{Seal: body, Signature: Sign(s.Key, body)})
	if err != nil {
		return Seal{}, err
	}
	item := Seal{Day: day, SealedAt: record.SealedAt, Digest: digest(body), Hosts: len(record.Hosts), Segments: len(record.Segments), PanelSeq: record.Panel.Seq, Copies: []Copy{}, Envelope: envelope}
	if _, err = s.DB.ExecContext(ctx, `INSERT INTO audit_seals (`+sealColumns+`) VALUES (?,?,?,?,?,?,?,?)`, item.Day, stamp(item.SealedAt), item.Digest, string(envelope), item.Hosts, item.Segments, item.PanelSeq, "[]"); err != nil {
		// Another pass sealed it meanwhile.
		if existing, getErr := s.Get(ctx, day); getErr == nil {
			return existing, nil
		}
		return Seal{}, err
	}
	return s.Push(ctx, day)
}

// Push copies a seal to the targets it has not reached yet.
func (s *Sealer) Push(ctx context.Context, day string) (Seal, error) {
	item, err := s.Get(ctx, day)
	if err != nil || s.Remote == nil {
		return item, err
	}
	targets, err := s.Remote.Targets(ctx)
	if err != nil {
		return item, err
	}
	done := map[string]Copy{}
	for _, c := range item.Copies {
		done[c.TargetID] = c
	}
	pushEvents := s.Events != nil && s.PushEvents != nil && s.PushEvents(ctx)
	copies := []Copy{}
	for _, target := range targets {
		previous, seen := done[target.ID]
		if seen && previous.Error == "" {
			copies = append(copies, previous)
			continue
		}
		entry := Copy{TargetID: target.ID, TargetName: target.Name, At: s.now().UTC()}
		err := s.Remote.Put(ctx, target.ID, ObjectName(day), bytes.NewReader(item.Envelope))
		if err == nil && pushEvents {
			from, to, _ := s.DayRange(day)
			var buffer bytes.Buffer
			if err = s.Events(ctx, from, to, &buffer); err == nil {
				err = s.Remote.Put(ctx, target.ID, EventsName(day), &buffer)
			}
		}
		if err != nil {
			entry.Error = clip(err.Error())
		}
		copies = append(copies, entry)
	}
	raw, _ := json.Marshal(copies)
	if _, err = s.DB.ExecContext(ctx, `UPDATE audit_seals SET copies = ? WHERE day = ?`, string(raw), day); err != nil {
		return item, err
	}
	item.Copies = copies
	if len(targets) > 0 && !item.Copied() && s.Failed != nil {
		s.Failed(ctx, "审计封存未能异地保存 / Audit seal not copied offsite", "第 "+day+" 天的审计封存没有复制到任何异地目标："+firstError(copies)+"。 The audit seal of "+day+" reached no offsite target: "+firstError(copies)+".")
	}
	return item, nil
}

func firstError(copies []Copy) string {
	for _, c := range copies {
		if c.Error != "" {
			return c.TargetName + ": " + c.Error
		}
	}
	return ""
}

func clip(text string) string {
	if len(text) > 300 {
		return text[:300]
	}
	return text
}

// Pass seals the days that ended and are not sealed yet (from 00:10, up to
// a week back) and retries copies that failed in the last week.
func (s *Sealer) Pass(ctx context.Context) {
	now := s.now().In(s.location())
	midnight := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, s.location())
	if now.Before(midnight.Add(10 * time.Minute)) {
		midnight = midnight.AddDate(0, 0, -1)
	}
	var first string
	_ = s.ensure(ctx)
	if s.DB != nil {
		_ = s.DB.QueryRowContext(ctx, `SELECT MIN(day) FROM audit_seals`).Scan(&first)
	}
	for back := 7; back >= 1; back-- {
		day := midnight.AddDate(0, 0, -back).Format("2006-01-02")
		if first == "" && back > 1 {
			continue // a new panel starts with yesterday
		}
		if first != "" && day < first {
			continue
		}
		if _, err := s.Seal(ctx, day); err != nil && ctx.Err() == nil {
			log.Printf("audit seal of %s: %v", day, err)
		}
	}
	recent, err := s.List(ctx, 7)
	if err != nil {
		return
	}
	for _, item := range recent {
		failed := false
		for _, c := range item.Copies {
			failed = failed || c.Error != ""
		}
		if failed || len(item.Copies) == 0 {
			_, _ = s.Push(ctx, item.Day)
		}
	}
}

// Run seals every day shortly after midnight.
func (s *Sealer) Run(ctx context.Context) {
	timer := time.NewTimer(2 * time.Minute)
	defer timer.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-timer.C:
		}
		s.Pass(ctx)
		timer.Reset(10 * time.Minute)
	}
}

// ---- checks ----

// Problem is one thing a check found wrong.
type Problem struct {
	Day    string `json:"day"`
	Kind   string `json:"kind"` // signature | link | panel | host | segment | offsite | offsite_missing
	HostID string `json:"hostId,omitempty"`
	Ref    string `json:"ref,omitempty"`
	Detail string `json:"detail,omitempty"`
}

// Check is the result of checking the recent seals.
type Check struct {
	CheckedAt time.Time `json:"checkedAt"`
	Seals     int       `json:"seals"`
	// Compared counts seals compared with an offsite copy.
	Compared int `json:"compared"`
	// Removed counts sealed segments retention removed since (expected).
	Removed  int       `json:"removed"`
	Problems []Problem `json:"problems"`
}

// Intact says the check found nothing wrong.
func (c Check) Intact() bool { return len(c.Problems) == 0 }

// Verify checks the newest seals: their signature and chain, that the chain
// links and segments they name still hash the same, and that the copy at
// an offsite target is the same file.
func (s *Sealer) Verify(ctx context.Context, days int) (Check, error) {
	out := Check{CheckedAt: s.now().UTC(), Problems: []Problem{}}
	seals, err := s.List(ctx, days)
	if err != nil {
		return out, err
	}
	out.Seals = len(seals)
	for index, item := range seals {
		var envelope Envelope
		var record Record
		if len(s.Key) == 0 || json.Unmarshal(item.Envelope, &envelope) != nil || json.Unmarshal(envelope.Seal, &record) != nil || !hmac.Equal([]byte(Sign(s.Key, envelope.Seal)), []byte(envelope.Signature)) || digest(envelope.Seal) != item.Digest {
			out.Problems = append(out.Problems, Problem{Day: item.Day, Kind: "signature"})
			continue
		}
		if index+1 < len(seals) && record.Previous != seals[index+1].Digest {
			out.Problems = append(out.Problems, Problem{Day: item.Day, Kind: "link"})
		}
		if s.PanelHashAt != nil && record.Panel.Seq > 0 {
			hash, found, err := s.PanelHashAt(ctx, record.Panel.Seq)
			if err != nil || !found || hash != record.Panel.Hash {
				out.Problems = append(out.Problems, Problem{Day: item.Day, Kind: "panel", Ref: fmt.Sprint(record.Panel.Seq)})
			}
		}
		if s.HostHashAt != nil {
			for _, head := range record.Hosts {
				if head.Seq == 0 {
					continue
				}
				hash, found, err := s.HostHashAt(ctx, head.HostID, head.Seq)
				if err != nil || !found || hash != head.Hash {
					out.Problems = append(out.Problems, Problem{Day: item.Day, Kind: "host", HostID: head.HostID, Ref: fmt.Sprint(head.Seq)})
				}
			}
		}
		if s.Digest != nil {
			for _, segment := range record.Segments {
				sum, exists, err := s.Digest(ctx, segment.ID)
				switch {
				case err != nil:
				case !exists:
					out.Removed++
				case sum != segment.SHA256:
					out.Problems = append(out.Problems, Problem{Day: item.Day, Kind: "segment", HostID: segment.HostID, Ref: segment.ID, Detail: segment.Source})
				}
			}
		}
		if s.Remote != nil {
			compared := false
			for _, c := range item.Copies {
				if c.Error != "" || compared {
					continue
				}
				reader, err := s.Remote.Get(ctx, c.TargetID, ObjectName(item.Day))
				if err != nil {
					out.Problems = append(out.Problems, Problem{Day: item.Day, Kind: "offsite_missing", Ref: c.TargetName, Detail: clip(err.Error())})
					continue
				}
				remote, err := io.ReadAll(io.LimitReader(reader, 16<<20))
				reader.Close()
				if err != nil {
					continue
				}
				compared = true
				out.Compared++
				if !bytes.Equal(bytes.TrimSpace(remote), bytes.TrimSpace(item.Envelope)) {
					out.Problems = append(out.Problems, Problem{Day: item.Day, Kind: "offsite", Ref: c.TargetName})
				}
			}
		}
	}
	return out, nil
}

// VerifyFile checks a seal file someone downloaded or fetched from a target.
func VerifyFile(key, data []byte) (Record, bool) {
	var envelope Envelope
	var record Record
	if len(key) == 0 || json.Unmarshal(data, &envelope) != nil || json.Unmarshal(envelope.Seal, &record) != nil {
		return record, false
	}
	return record, hmac.Equal([]byte(strings.ToLower(Sign(key, envelope.Seal))), []byte(strings.ToLower(envelope.Signature)))
}

// ---- small state ----

// SaveState keeps a small JSON value (id 1: the latest health check, id 2:
// archive settings).
func (s *Sealer) SaveState(ctx context.Context, id int, value any) error {
	if err := s.ensure(ctx); err != nil {
		return err
	}
	raw, err := json.Marshal(value)
	if err != nil {
		return err
	}
	result, err := s.DB.ExecContext(ctx, `UPDATE audit_seal_state SET value = ? WHERE id = ?`, string(raw), id)
	if err != nil {
		return err
	}
	if changed, _ := result.RowsAffected(); changed == 0 {
		_, err = s.DB.ExecContext(ctx, `INSERT INTO audit_seal_state (id, value) VALUES (?, ?)`, id, string(raw))
	}
	return err
}

// LoadState reads a value SaveState kept; found is false when none is.
func (s *Sealer) LoadState(ctx context.Context, id int, into any) (bool, error) {
	if err := s.ensure(ctx); err != nil {
		return false, err
	}
	var raw string
	err := s.DB.QueryRowContext(ctx, `SELECT value FROM audit_seal_state WHERE id = ?`, id).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return true, json.Unmarshal([]byte(raw), into)
}
