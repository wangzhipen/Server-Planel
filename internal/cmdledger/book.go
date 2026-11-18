package cmdledger

import (
	"bufio"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"sync"
	"time"
)

// MaxBookBytes is when the Agent's ledger file rolls over to ledger.jsonl.1
// (one older file is kept; the chain continues across the roll).
const MaxBookBytes = 16 << 20

// Book is the Agent's side of the ledger: an append-only file whose entries
// form an HMAC chain. Each entry is also handed to Emit, which ships it to
// the panel with the host's other audit events.
type Book struct {
	Path string
	Key  []byte
	Emit func(Entry)
	Now  func() time.Time

	mu     sync.Mutex
	loaded bool
	seq    int64
	prev   string
}

// OpenBook prepares the ledger file in dir.
func OpenBook(dir string, key []byte, emit func(Entry)) (*Book, error) {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	book := &Book{Path: filepath.Join(dir, "ledger.jsonl"), Key: key, Emit: emit}
	book.mu.Lock()
	defer book.mu.Unlock()
	if err := book.load(); err != nil {
		return nil, err
	}
	return book, nil
}

// load finds where the chain stands: the last entry of the current file, or
// of the rolled one when the current file is new.
func (b *Book) load() error {
	if b.loaded {
		return nil
	}
	for _, path := range []string{b.Path, b.Path + ".1"} {
		last, err := lastEntry(path)
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
		if last.Hash != "" {
			b.seq, b.prev = last.Seq, last.Hash
			break
		}
	}
	b.loaded = true
	return nil
}

func lastEntry(path string) (Entry, error) {
	file, err := os.Open(path)
	if err != nil {
		return Entry{}, err
	}
	defer file.Close()
	var last Entry
	scanner := bufio.NewScanner(file)
	scanner.Buffer(make([]byte, 64<<10), 1<<20)
	for scanner.Scan() {
		var entry Entry
		// A torn last line (power loss mid-write) is skipped; the next
		// entry chains to the last whole one.
		if json.Unmarshal(scanner.Bytes(), &entry) == nil && entry.Hash != "" {
			last = entry
		}
	}
	return last, scanner.Err()
}

// Append adds an entry (Seq, At, Prev and Hash are filled in) and emits it.
func (b *Book) Append(entry Entry) (Entry, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if err := b.load(); err != nil {
		return Entry{}, err
	}
	now := time.Now
	if b.Now != nil {
		now = b.Now
	}
	entry.Seq = b.seq + 1
	entry.At = now().UTC().Format(time.RFC3339Nano)
	entry.Summary = Clip(entry.Summary)
	entry.Prev = b.prev
	entry.Hash = Sign(b.Key, entry)
	line, err := json.Marshal(entry)
	if err != nil {
		return Entry{}, err
	}
	if info, statErr := os.Stat(b.Path); statErr == nil && info.Size()+int64(len(line)) > MaxBookBytes {
		if err := os.Rename(b.Path, b.Path+".1"); err != nil {
			return Entry{}, err
		}
	}
	file, err := os.OpenFile(b.Path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		return Entry{}, err
	}
	_, err = file.Write(append(line, '\n'))
	if syncErr := file.Sync(); err == nil {
		err = syncErr
	}
	if closeErr := file.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return Entry{}, err
	}
	b.seq, b.prev = entry.Seq, entry.Hash
	if b.Emit != nil {
		b.Emit(entry)
	}
	return entry, nil
}

// Verify checks entries in order against key, starting after prev (empty
// for the first entry ever). It returns the index of the first entry that
// does not follow, or -1.
func Verify(key []byte, prev string, prevSeq int64, entries []Entry) int {
	for index, entry := range entries {
		if entry.Prev != prev || entry.Seq != prevSeq+1 || !hmacEqual(Sign(key, entry), entry.Hash) {
			return index
		}
		prev, prevSeq = entry.Hash, entry.Seq
	}
	return -1
}

func hmacEqual(a, b string) bool {
	if len(a) != len(b) {
		return false
	}
	var diff byte
	for i := 0; i < len(a); i++ {
		diff |= a[i] ^ b[i]
	}
	return diff == 0
}
