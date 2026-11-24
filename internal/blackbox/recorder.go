package blackbox

import (
	"bufio"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Recorder keeps the readings in one file per minute under Dir, deletes
// what is older than Keep (or beyond MaxBytes), and seals windows into
// Dir/sealed until they are uploaded. A line cut short by a power loss is
// skipped when read.
type Recorder struct {
	Dir string
	// Interval is the seconds between readings (1, or 5 on a small host).
	Interval int
	Now      func() time.Time

	mu      sync.Mutex
	file    *os.File
	minute  int64
	pending []request
	loaded  bool
}

type line struct {
	Point []float64 `json:"p,omitempty"`
	Top   *Top      `json:"top,omitempty"`
}

type request struct {
	Reason string    `json:"reason"`
	Detail string    `json:"detail,omitempty"`
	From   time.Time `json:"from"`
	To     time.Time `json:"to"`
}

// MaxSealed is how many sealed segments wait for upload at most; the
// oldest go first.
const MaxSealed = 20

func (r *Recorder) now() time.Time {
	if r.Now != nil {
		return r.Now()
	}
	return time.Now()
}

func (r *Recorder) sealedDir() string { return filepath.Join(r.Dir, "sealed") }

// Record appends one reading. point[ColTime] is its time.
func (r *Recorder) Record(point []float64) error {
	if len(point) != Columns {
		return ErrInvalid
	}
	return r.write(int64(point[ColTime]), line{Point: point})
}

// RecordTop appends a top list.
func (r *Recorder) RecordTop(top Top) error {
	return r.write(top.At, line{Top: &top})
}

func (r *Recorder) write(at int64, entry line) error {
	data, err := json.Marshal(entry)
	if err != nil {
		return err
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	minute := at / 60
	if r.file == nil || minute != r.minute {
		if r.file != nil {
			_ = r.file.Close()
			r.file = nil
		}
		if err := os.MkdirAll(r.Dir, 0o700); err != nil {
			return err
		}
		file, err := os.OpenFile(filepath.Join(r.Dir, fmt.Sprintf("rec-%d.jsonl", minute)), os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
		if err != nil {
			return err
		}
		r.file, r.minute = file, minute
		r.pruneLocked()
	}
	_, err = r.file.Write(append(data, '\n'))
	return err
}

// Close closes the current file.
func (r *Recorder) Close() {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.file != nil {
		_ = r.file.Close()
		r.file = nil
	}
}

type recFile struct {
	minute int64
	path   string
	size   int64
}

func (r *Recorder) files() []recFile {
	entries, _ := os.ReadDir(r.Dir)
	out := []recFile{}
	for _, entry := range entries {
		name := entry.Name()
		if entry.IsDir() || !strings.HasPrefix(name, "rec-") || !strings.HasSuffix(name, ".jsonl") {
			continue
		}
		minute, err := strconv.ParseInt(strings.TrimSuffix(strings.TrimPrefix(name, "rec-"), ".jsonl"), 10, 64)
		if err != nil {
			continue
		}
		info, err := entry.Info()
		if err != nil {
			continue
		}
		out = append(out, recFile{minute: minute, path: filepath.Join(r.Dir, name), size: info.Size()})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].minute < out[j].minute })
	return out
}

// pruneLocked deletes minutes older than Keep, then the oldest ones while
// the files are over MaxBytes.
func (r *Recorder) pruneLocked() {
	files := r.files()
	oldest := r.now().Add(-Keep).Unix() / 60
	total := int64(0)
	for _, file := range files {
		total += file.size
	}
	for _, file := range files {
		if file.minute == r.minute {
			break
		}
		if file.minute < oldest || total > MaxBytes {
			_ = os.Remove(file.path)
			total -= file.size
		}
	}
}

// read returns the readings and top lists between from and to.
func (r *Recorder) read(from, to time.Time) ([][]float64, []Top) {
	points, tops := [][]float64{}, []Top{}
	start, end := from.Unix(), to.Unix()
	for _, file := range r.files() {
		if file.minute < start/60 || file.minute > end/60 {
			continue
		}
		handle, err := os.Open(file.path)
		if err != nil {
			continue
		}
		scanner := bufio.NewScanner(handle)
		scanner.Buffer(make([]byte, 64*1024), 1<<20)
		for scanner.Scan() {
			var entry line
			if json.Unmarshal(scanner.Bytes(), &entry) != nil {
				continue
			}
			switch {
			case len(entry.Point) == Columns:
				if at := int64(entry.Point[ColTime]); at >= start && at <= end {
					points = append(points, entry.Point)
				}
			case entry.Top != nil:
				if entry.Top.At >= start && entry.Top.At <= end {
					tops = append(tops, *entry.Top)
				}
			}
		}
		_ = handle.Close()
	}
	sort.SliceStable(points, func(i, j int) bool { return points[i][ColTime] < points[j][ColTime] })
	sort.SliceStable(tops, func(i, j int) bool { return tops[i].At < tops[j].At })
	return points, tops
}

// Last is the time of the newest reading on disk.
func (r *Recorder) Last() (time.Time, bool) {
	files := r.files()
	for i := len(files) - 1; i >= 0; i-- {
		minute := files[i].minute
		points, _ := r.read(time.Unix(minute*60, 0), time.Unix(minute*60+59, 0))
		if len(points) > 0 {
			return time.Unix(int64(points[len(points)-1][ColTime]), 0), true
		}
	}
	return time.Time{}, false
}

// Seal writes the window between from and to as a segment waiting for
// upload and returns its file name.
func (r *Recorder) Seal(reason, detail string, from, to time.Time) (string, error) {
	r.mu.Lock()
	if r.file != nil {
		_ = r.file.Sync()
	}
	r.mu.Unlock()
	points, tops := r.read(from, to)
	if len(points) > MaxSegmentPoints {
		points = points[len(points)-MaxSegmentPoints:]
	}
	if len(tops) > MaxSegmentTops {
		tops = tops[len(tops)-MaxSegmentTops:]
	}
	interval := r.Interval
	if interval <= 0 {
		interval = 1
	}
	segment := Segment{Version: 1, Reason: reason, Detail: detail, From: from.UTC(), To: to.UTC(), Interval: interval, Points: points, Tops: tops}
	if err := segment.Check(); err != nil {
		return "", err
	}
	data, err := json.Marshal(segment)
	if err != nil {
		return "", err
	}
	if err := os.MkdirAll(r.sealedDir(), 0o700); err != nil {
		return "", err
	}
	name := fmt.Sprintf("%d-%s.json", to.UnixNano(), reason)
	temporary := filepath.Join(r.sealedDir(), name+".tmp")
	if err := os.WriteFile(temporary, data, 0o600); err != nil {
		return "", err
	}
	if err := os.Rename(temporary, filepath.Join(r.sealedDir(), name)); err != nil {
		return "", err
	}
	sealed := r.Sealed()
	for len(sealed) > MaxSealed {
		_ = os.Remove(filepath.Join(r.sealedDir(), sealed[0]))
		sealed = sealed[1:]
	}
	return name, nil
}

// Sealed lists the segments waiting for upload, oldest first.
func (r *Recorder) Sealed() []string {
	entries, _ := os.ReadDir(r.sealedDir())
	out := []string{}
	for _, entry := range entries {
		if !entry.IsDir() && strings.HasSuffix(entry.Name(), ".json") {
			out = append(out, entry.Name())
		}
	}
	sort.Strings(out)
	return out
}

// Load reads a sealed segment.
func (r *Recorder) Load(name string) (Segment, error) {
	var segment Segment
	data, err := os.ReadFile(filepath.Join(r.sealedDir(), filepath.Base(name)))
	if err != nil {
		return segment, err
	}
	if err := json.Unmarshal(data, &segment); err != nil {
		return segment, err
	}
	return segment, segment.Check()
}

// Uploaded removes a segment the panel accepted (or rejected for good).
func (r *Recorder) Uploaded(name string) {
	_ = os.Remove(filepath.Join(r.sealedDir(), filepath.Base(name)))
}

// Request asks for the window around at: Before it now, After it once that
// time has passed. A request inside a window already waiting extends it.
func (r *Recorder) Request(reason, detail string, at time.Time) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.loadLocked()
	from, to := at.Add(-Before), at.Add(After)
	for index, waiting := range r.pending {
		if !at.Before(waiting.From) && !at.After(waiting.To) {
			if to.After(waiting.To) {
				r.pending[index].To = to
			}
			if detail != "" && !strings.Contains(waiting.Detail, detail) && len(waiting.Detail) < 400 {
				r.pending[index].Detail = strings.TrimSpace(waiting.Detail + "; " + detail)
			}
			r.saveLocked()
			return
		}
	}
	r.pending = append(r.pending, request{Reason: reason, Detail: detail, From: from, To: to})
	r.saveLocked()
}

// Due seals the requests whose window has ended (all of them when flush is
// set, cut at now) and returns how many it sealed.
func (r *Recorder) Due(flush bool) int {
	now := r.now()
	r.mu.Lock()
	r.loadLocked()
	ready, waiting := []request{}, []request{}
	for _, item := range r.pending {
		if !now.Before(item.To) || flush {
			if item.To.After(now) {
				item.To = now
			}
			ready = append(ready, item)
		} else {
			waiting = append(waiting, item)
		}
	}
	r.pending = waiting
	r.saveLocked()
	r.mu.Unlock()
	sealed := 0
	for _, item := range ready {
		if !item.To.After(item.From) {
			continue
		}
		if _, err := r.Seal(item.Reason, item.Detail, item.From, item.To); err == nil {
			sealed++
		}
	}
	return sealed
}

// Pending is how many requests wait for their window to end.
func (r *Recorder) Pending() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.loadLocked()
	return len(r.pending)
}

func (r *Recorder) pendingPath() string { return filepath.Join(r.Dir, "pending.json") }

func (r *Recorder) loadLocked() {
	if r.loaded {
		return
	}
	r.loaded = true
	data, err := os.ReadFile(r.pendingPath())
	if err == nil {
		_ = json.Unmarshal(data, &r.pending)
	}
}

func (r *Recorder) saveLocked() {
	data, err := json.Marshal(r.pending)
	if err != nil {
		return
	}
	if os.MkdirAll(r.Dir, 0o700) == nil {
		_ = os.WriteFile(r.pendingPath(), data, 0o600)
	}
}

// Start marks the Agent as running for this boot and reports whether the
// previous boot ended without the Agent stopping: the marker is still there
// and names another boot. The window before the last reading is then
// sealed as an unclean reboot.
func (r *Recorder) Start(bootID string) (bool, error) {
	if err := os.MkdirAll(r.Dir, 0o700); err != nil {
		return false, err
	}
	marker := filepath.Join(r.Dir, "running")
	unclean := false
	if previous, err := os.ReadFile(marker); err == nil {
		previousBoot := strings.TrimSpace(string(previous))
		if previousBoot != "" && bootID != "" && previousBoot != bootID {
			if last, ok := r.Last(); ok {
				if _, err := r.Seal(ReasonReboot, "", last.Add(-Before), last.Add(time.Second)); err == nil {
					unclean = true
				}
			}
		}
	}
	return unclean, os.WriteFile(marker, []byte(bootID+"\n"), 0o600)
}

// Stop clears the running marker: the Agent stopped on purpose (a service
// stop, or a clean shutdown of the host).
func (r *Recorder) Stop() {
	r.Due(true)
	r.Close()
	_ = os.Remove(filepath.Join(r.Dir, "running"))
}
