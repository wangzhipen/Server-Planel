package logaudit

import (
	"bufio"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"
)

// Archived segments (next-phase batch 2, decision of 2026-12-15).
//
// Events older than ArchiveAfter leave the database for gzip-compressed
// segments in the panel's data folder (about a fifth of the space). A
// segment holds a run of one host's chain, every column included, and the
// database keeps its manifest: range, first link, last hash and the file's
// SHA-256. Moving the run out moves the host's anchor to its last record, as
// retention does, so the chain left in the database verifies on its own;
// verification also walks the segments, so the whole chain from the oldest
// kept record is still checked. Lists that reach past the database read the
// segments that overlap. Retention (180 days by default, legal holds
// included) removes whole segments.

// ArchiveAfter is how old an event is when it moves to a segment.
const ArchiveAfter = 30 * 24 * time.Hour

// segmentRows bounds one segment.
const segmentRows = 20000

var archiveSchema = []string{
	`CREATE TABLE IF NOT EXISTS log_audit_segments (host_id TEXT NOT NULL, first_seq BIGINT NOT NULL, last_seq BIGINT NOT NULL, first_at TEXT NOT NULL, last_at TEXT NOT NULL, last_received TEXT NOT NULL, events BIGINT NOT NULL, prev_hash TEXT NOT NULL, last_hash TEXT NOT NULL, file TEXT NOT NULL, sha256 TEXT NOT NULL, bytes BIGINT NOT NULL, created_at TEXT NOT NULL, PRIMARY KEY (host_id, first_seq))`,
}

func init() { schema = append(schema, archiveSchema...) }

// Segment is one archived run of a host's chain.
type Segment struct {
	HostID       string    `json:"hostId"`
	FirstSeq     int64     `json:"firstSeq"`
	LastSeq      int64     `json:"lastSeq"`
	FirstAt      time.Time `json:"firstAt"`
	LastAt       time.Time `json:"lastAt"`
	LastReceived time.Time `json:"lastReceived"`
	Events       int64     `json:"events"`
	PrevHash     string    `json:"-"`
	LastHash     string    `json:"-"`
	File         string    `json:"file"`
	SHA256       string    `json:"sha256"`
	Bytes        int64     `json:"bytes"`
}

// archivedEvent is an event as a segment line: the chain columns travel too.
type archivedEvent struct {
	Event
	Prev string `json:"prev"`
	Link string `json:"hash"`
}

var unsafeName = regexp.MustCompile(`[^A-Za-z0-9._-]`)

const segmentColumns = `host_id, first_seq, last_seq, first_at, last_at, last_received, events, prev_hash, last_hash, file, sha256, bytes`

func scanSegment(rows interface{ Scan(...any) error }) (Segment, error) {
	var seg Segment
	var first, last, received string
	err := rows.Scan(&seg.HostID, &seg.FirstSeq, &seg.LastSeq, &first, &last, &received, &seg.Events, &seg.PrevHash, &seg.LastHash, &seg.File, &seg.SHA256, &seg.Bytes)
	seg.FirstAt, seg.LastAt, seg.LastReceived = parseStamp(first), parseStamp(last), parseStamp(received)
	return seg, err
}

// Segments lists archived segments, oldest first; hostID "" for every host.
func (s *SQLStore) Segments(ctx context.Context, hostID string) ([]Segment, error) {
	if err := s.ensure(ctx); err != nil {
		return nil, err
	}
	query, args := `SELECT `+segmentColumns+` FROM log_audit_segments`, []any{}
	if hostID != "" {
		query, args = query+` WHERE host_id = ?`, append(args, hostID)
	}
	rows, err := s.db.QueryContext(ctx, query+` ORDER BY host_id, first_seq`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Segment{}
	for rows.Next() {
		seg, err := scanSegment(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, seg)
	}
	return out, rows.Err()
}

// Archive moves events received before cutoff into segments under the
// store's ArchiveDir; it returns how many moved. Without an ArchiveDir it
// does nothing.
func (s *SQLStore) Archive(ctx context.Context, cutoff time.Time) (int, error) {
	if s.ArchiveDir == "" {
		return 0, nil
	}
	if err := s.ensure(ctx); err != nil {
		return 0, err
	}
	rows, err := s.db.QueryContext(ctx, `SELECT host_id, MAX(chain_seq) FROM log_audit_events WHERE received_at < ? GROUP BY host_id`, stamp(cutoff))
	if err != nil {
		return 0, err
	}
	marks := map[string]int64{}
	for rows.Next() {
		var host string
		var seq int64
		if err = rows.Scan(&host, &seq); err != nil {
			rows.Close()
			return 0, err
		}
		marks[host] = seq
	}
	rows.Close()
	hosts := make([]string, 0, len(marks))
	for host := range marks {
		hosts = append(hosts, host)
	}
	sort.Strings(hosts)
	moved := 0
	for _, host := range hosts {
		for {
			count, err := s.archiveRun(ctx, host, marks[host])
			moved += count
			if err != nil {
				return moved, err
			}
			if count < segmentRows {
				break
			}
		}
	}
	return moved, nil
}

// archiveRun writes the next segment of a host, up to chain position upTo.
func (s *SQLStore) archiveRun(ctx context.Context, host string, upTo int64) (int, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT `+eventColumns+` FROM log_audit_events WHERE host_id = ? AND chain_seq <= ? ORDER BY chain_seq LIMIT ?`, host, upTo, segmentRows)
	if err != nil {
		return 0, err
	}
	events := []Event{}
	for rows.Next() {
		event, err := scanEvent(rows)
		if err != nil {
			rows.Close()
			return 0, err
		}
		events = append(events, event)
	}
	rows.Close()
	if err := rows.Err(); err != nil || len(events) == 0 {
		return 0, err
	}
	first, last := events[0], events[len(events)-1]
	dir := filepath.Join(s.ArchiveDir, unsafeName.ReplaceAllString(host, "_"))
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return 0, err
	}
	name := fmt.Sprintf("%012d-%012d.jsonl.gz", first.ChainSeq, last.ChainSeq)
	path := filepath.Join(dir, name)
	sum, size, err := writeSegment(path, events)
	if err != nil {
		return 0, err
	}
	seg := Segment{HostID: host, FirstSeq: first.ChainSeq, LastSeq: last.ChainSeq, FirstAt: first.At, LastAt: first.At, Events: int64(len(events)), PrevHash: first.PrevHash, LastHash: last.Hash, File: filepath.Join(filepath.Base(dir), name), SHA256: sum, Bytes: size}
	for _, event := range events {
		if event.At.Before(seg.FirstAt) {
			seg.FirstAt = event.At
		}
		if event.At.After(seg.LastAt) {
			seg.LastAt = event.At
		}
		if event.ReceivedAt.After(seg.LastReceived) {
			seg.LastReceived = event.ReceivedAt
		}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		os.Remove(path)
		return 0, err
	}
	fail := func(err error) (int, error) {
		tx.Rollback()
		os.Remove(path)
		return 0, err
	}
	if _, err = tx.ExecContext(ctx, `INSERT INTO log_audit_segments (`+segmentColumns+`, created_at) VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?)`,
		seg.HostID, seg.FirstSeq, seg.LastSeq, stamp(seg.FirstAt), stamp(seg.LastAt), stamp(seg.LastReceived), seg.Events, seg.PrevHash, seg.LastHash, seg.File, seg.SHA256, seg.Bytes, stamp(time.Now())); err != nil {
		return fail(err)
	}
	if _, err = tx.ExecContext(ctx, `DELETE FROM log_audit_events WHERE host_id = ? AND chain_seq <= ?`, host, seg.LastSeq); err != nil {
		return fail(err)
	}
	if err = moveAnchor(ctx, tx, host, seg.LastSeq, seg.LastHash); err != nil {
		return fail(err)
	}
	if err = tx.Commit(); err != nil {
		os.Remove(path)
		return 0, err
	}
	return len(events), nil
}

// moveAnchor sets a host's anchor (the last record no longer in the table).
func moveAnchor(ctx context.Context, tx *sql.Tx, host string, seq int64, hash string) error {
	updated, err := tx.ExecContext(ctx, `UPDATE log_audit_anchors SET chain_seq = ?, hash = ?, moved_at = ? WHERE host_id = ?`, seq, hash, stamp(time.Now()), host)
	if err != nil {
		return err
	}
	if changed, _ := updated.RowsAffected(); changed == 0 {
		_, err = tx.ExecContext(ctx, `INSERT INTO log_audit_anchors (host_id, chain_seq, hash, moved_at) VALUES (?,?,?,?)`, host, seq, hash, stamp(time.Now()))
	}
	return err
}

// writeSegment writes events as gzip JSON lines (through a temporary file,
// synced) and returns the file's SHA-256 and size.
func writeSegment(path string, events []Event) (string, int64, error) {
	temp := path + ".part"
	file, err := os.OpenFile(temp, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o600)
	if err != nil {
		return "", 0, err
	}
	hash := sha256.New()
	zip, _ := gzip.NewWriterLevel(io.MultiWriter(file, hash), gzip.BestCompression)
	encoder := json.NewEncoder(zip)
	for _, event := range events {
		if err = encoder.Encode(archivedEvent{Event: event, Prev: event.PrevHash, Link: event.Hash}); err != nil {
			break
		}
	}
	if err == nil {
		err = zip.Close()
	}
	if err == nil {
		err = file.Sync()
	}
	info, statErr := file.Stat()
	closeErr := file.Close()
	if err == nil {
		err = errors.Join(statErr, closeErr)
	}
	if err == nil {
		err = os.Rename(temp, path)
	}
	if err != nil {
		os.Remove(temp)
		return "", 0, err
	}
	return hex.EncodeToString(hash.Sum(nil)), info.Size(), nil
}

// readSegment calls each for every event of a segment, after checking the
// file is the one the manifest names.
func (s *SQLStore) readSegment(seg Segment, each func(Event) bool) error {
	raw, err := os.ReadFile(filepath.Join(s.ArchiveDir, seg.File))
	if err != nil {
		return err
	}
	sum := sha256.Sum256(raw)
	if hex.EncodeToString(sum[:]) != seg.SHA256 {
		return errSegmentChanged
	}
	zip, err := gzip.NewReader(bytes.NewReader(raw))
	if err != nil {
		return err
	}
	defer zip.Close()
	scanner := bufio.NewScanner(zip)
	scanner.Buffer(make([]byte, 64*1024), 4<<20)
	for scanner.Scan() {
		var line archivedEvent
		if err := json.Unmarshal(scanner.Bytes(), &line); err != nil {
			return err
		}
		line.Event.PrevHash, line.Event.Hash = line.Prev, line.Link
		if line.Event.Fields == nil {
			line.Event.Fields = map[string]string{}
		}
		if !each(line.Event) {
			return nil
		}
	}
	return scanner.Err()
}

var errSegmentChanged = errors.New("archived segment does not match its manifest")

// verifySegments checks a host's segments: each file against its manifest,
// each record's hash and link, and the run up to the anchor. It returns the
// records checked and where the chain is broken (0 when intact).
func (s *SQLStore) verifySegments(ctx context.Context, hostID string, anchorSeq int64, anchorHash string) (int, int64, string, error) {
	segments, err := s.Segments(ctx, hostID)
	if err != nil || len(segments) == 0 {
		return 0, 0, "", err
	}
	checked := 0
	var expected int64
	previous := ""
	for index, seg := range segments {
		if index == 0 {
			// Retention may have removed older segments: the oldest kept one
			// starts the chain.
			expected, previous = seg.FirstSeq, seg.PrevHash
		}
		if seg.FirstSeq != expected || seg.PrevHash != previous {
			return checked, seg.FirstSeq, "missing", nil
		}
		broken, problem := int64(0), ""
		count := int64(0)
		err := s.readSegment(seg, func(event Event) bool {
			count++
			checked++
			switch {
			case event.ChainSeq != expected:
				broken, problem = event.ChainSeq, "missing"
			case event.PrevHash != previous:
				broken, problem = event.ChainSeq, "link"
			case !hmac.Equal([]byte(hashEvent(s.key, event)), []byte(event.Hash)):
				broken, problem = event.ChainSeq, "changed"
			}
			expected, previous = event.ChainSeq+1, event.Hash
			return broken == 0
		})
		if errors.Is(err, errSegmentChanged) || errors.Is(err, os.ErrNotExist) {
			return checked, seg.FirstSeq, "archive", nil
		}
		if err != nil {
			return checked, 0, "", err
		}
		if broken != 0 {
			return checked, broken, problem, nil
		}
		if count != seg.Events || previous != seg.LastHash {
			return checked, seg.FirstSeq, "archive", nil
		}
	}
	// Retention removes rows only up to where the segments end.
	if expected-1 > anchorSeq || (expected-1 == anchorSeq && previous != anchorHash) {
		return checked, expected - 1, "link", nil
	}
	return checked, 0, "", nil
}

// PurgeSegments removes segments whose newest record was received before
// cutoff (respecting a host's legal hold) and returns the events removed.
func (s *SQLStore) PurgeSegments(ctx context.Context, cutoff time.Time, holdFrom func(hostID string) time.Time) (int, error) {
	segments, err := s.Segments(ctx, "")
	if err != nil {
		return 0, err
	}
	removed := 0
	for _, seg := range segments {
		if !seg.LastReceived.Before(cutoff) {
			continue
		}
		if holdFrom != nil {
			if from := holdFrom(seg.HostID); !from.IsZero() && !seg.LastReceived.Before(from.Add(-time.Hour)) {
				continue
			}
		}
		if _, err := s.db.ExecContext(ctx, `DELETE FROM log_audit_segments WHERE host_id = ? AND first_seq = ?`, seg.HostID, seg.FirstSeq); err != nil {
			return removed, err
		}
		if err := os.Remove(filepath.Join(s.ArchiveDir, seg.File)); err != nil && !errors.Is(err, os.ErrNotExist) {
			return removed, err
		}
		removed += int(seg.Events)
	}
	return removed, nil
}

// matches applies a filter to one archived event (the SQL where clause, in Go).
func (filter Filter) matches(event Event, traced, attributed map[string]bool) bool {
	if filter.HostID != "" && event.HostID != filter.HostID {
		return false
	}
	if filter.Restricted {
		allowed := false
		for _, id := range filter.HostIDs {
			allowed = allowed || id == event.HostID
		}
		if !allowed {
			return false
		}
	}
	if len(filter.Kinds) > 0 && !contains(filter.Kinds, event.Kind) {
		return false
	}
	if len(filter.ExcludeKinds) > 0 && contains(filter.ExcludeKinds, event.Kind) {
		return false
	}
	if filter.Outcome != "" && event.Outcome != filter.Outcome {
		return false
	}
	if filter.TraceID != "" && event.TraceID != filter.TraceID && !traced[event.ID] {
		return false
	}
	if filter.AttributedTo != "" && !attributed[event.ID] {
		return false
	}
	if !filter.From.IsZero() && event.At.Before(filter.From) {
		return false
	}
	if !filter.To.IsZero() && !event.At.Before(filter.To) {
		return false
	}
	if query := strings.ToLower(strings.TrimSpace(filter.Query)); query != "" {
		query = strings.NewReplacer("%", "", "_", "").Replace(query)
		hay := strings.ToLower(event.Actor + "\x00" + event.Origin + "\x00" + event.Target + "\x00" + event.Message)
		if !strings.Contains(hay, query) {
			return false
		}
	}
	return true
}

func contains(list []string, value string) bool {
	for _, item := range list {
		if item == value {
			return true
		}
	}
	return false
}

// attributedIDs lists event IDs attributed to a trace or a user.
func (s *SQLStore) attributedIDs(ctx context.Context, column, value string) (map[string]bool, error) {
	out := map[string]bool{}
	if value == "" {
		return out, nil
	}
	rows, err := s.db.QueryContext(ctx, `SELECT event_id FROM log_audit_attribution WHERE `+column+` = ?`, value)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		out[id] = true
	}
	return out, rows.Err()
}

// archivedMatches returns the archived events a filter matches, newest
// first, and how many there are. Only segments overlapping the filter's
// hosts and time range are read.
func (s *SQLStore) archivedMatches(ctx context.Context, filter Filter, keep int) ([]Event, int, error) {
	if s.ArchiveDir == "" {
		return nil, 0, nil
	}
	segments, err := s.Segments(ctx, filter.HostID)
	if err != nil || len(segments) == 0 {
		return nil, 0, err
	}
	traced, err := s.attributedIDs(ctx, "trace_id", filter.TraceID)
	if err != nil {
		return nil, 0, err
	}
	attributed, err := s.attributedIDs(ctx, "user_id", filter.AttributedTo)
	if err != nil {
		return nil, 0, err
	}
	// Newest segments first, so the kept page fills from the top.
	sort.Slice(segments, func(i, j int) bool { return segments[i].LastAt.After(segments[j].LastAt) })
	total := 0
	out := []Event{}
	for _, seg := range segments {
		if filter.Restricted && !contains(filter.HostIDs, seg.HostID) {
			continue
		}
		if !filter.From.IsZero() && seg.LastAt.Before(filter.From) || !filter.To.IsZero() && !seg.FirstAt.Before(filter.To) {
			continue
		}
		err := s.readSegment(seg, func(event Event) bool {
			if filter.matches(event, traced, attributed) {
				total++
				if keep > 0 {
					out = append(out, event)
					if len(out) > keep*2 {
						sortNewest(out)
						out = out[:keep]
					}
				}
			}
			return true
		})
		if err != nil {
			return nil, 0, err
		}
	}
	sortNewest(out)
	if keep >= 0 && len(out) > keep {
		out = out[:keep]
	}
	return out, total, nil
}

func sortNewest(events []Event) {
	sort.SliceStable(events, func(i, j int) bool {
		if !events[i].At.Equal(events[j].At) {
			return events[i].At.After(events[j].At)
		}
		return events[i].ChainSeq > events[j].ChainSeq
	})
}
