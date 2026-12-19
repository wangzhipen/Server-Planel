package updates

import (
	"context"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

// The panel runs unprivileged and never installs a release itself. It checks
// the feed, downloads and verifies the package into the upgrade directory and
// writes upgrade.request; server-panel-upgrade.path starts the root unit
// (deploy/panel-upgrade.sh), which verifies again, runs deploy/upgrade.sh
// (database dump first, automatic rollback when the new release is unhealthy)
// and reports in upgrade-status.json.

var (
	ErrNoFeed     = errors.New("no update source is set")
	ErrUpToDate   = errors.New("this panel already runs the newest release of its channel")
	ErrBusy       = errors.New("an upgrade is already in progress")
	ErrNotInstall = errors.New("this server has no upgrade unit yet; it is installed by the next manual upgrade")
)

// KV is the panel settings store.
type KV interface {
	Get(context.Context, string) (string, bool, error)
	SetMany(context.Context, map[string]string) error
}

const configKey = "panel.update"

// Config is what an administrator chooses.
type Config struct {
	Channel string `json:"channel"`
	FeedURL string `json:"feedUrl"`
}

// Status is the upgrade the root unit last reported.
type Status struct {
	State   string    `json:"state"` // running | succeeded | failed
	Message string    `json:"message,omitempty"`
	From    string    `json:"from,omitempty"`
	To      string    `json:"to,omitempty"`
	At      time.Time `json:"at"`
}

// View is everything the settings page shows.
type View struct {
	Config    Config     `json:"config"`
	Current   string     `json:"current"`
	Latest    *Feed      `json:"latest,omitempty"`
	Available bool       `json:"available"`
	CheckedAt *time.Time `json:"checkedAt,omitempty"`
	CheckErr  string     `json:"checkError,omitempty"`
	// Download is the package being fetched, if any.
	Download *Progress `json:"download,omitempty"`
	Pending  bool      `json:"pending"`
	Last     *Status   `json:"last,omitempty"`
	// Installed: the root upgrade unit exists on this server.
	Installed bool `json:"installed"`
}

type Progress struct {
	Version string `json:"version"`
	Bytes   int64  `json:"bytes"`
	Size    int64  `json:"size"`
	Error   string `json:"error,omitempty"`
	Done    bool   `json:"done"`
}

type Upgrader struct {
	Settings KV
	// Dir is the upgrade directory shared with the root unit; Base the
	// installation (for the unit's presence).
	Dir, Base string
	Client    *http.Client
	Current   func() string
	Now       func() time.Time
	Key       func() (ed25519.PublicKey, error)
	Keys      func() ([]ed25519.PublicKey, error)

	mu        sync.Mutex
	latest    *Feed
	checkedAt *time.Time
	checkErr  string
	progress  *Progress
	wait      chan struct{}
}

func (s *Upgrader) now() time.Time {
	if s.Now != nil {
		return s.Now()
	}
	return time.Now()
}

func (s *Upgrader) dir() string {
	if s.Dir != "" {
		return s.Dir
	}
	return "/var/lib/server-panel/upgrade"
}

func (s *Upgrader) base() string {
	if s.Base != "" {
		return s.Base
	}
	return "/opt/server-panel"
}

func (s *Upgrader) client() *http.Client {
	if s.Client != nil {
		return s.Client
	}
	return &http.Client{Timeout: 30 * time.Minute}
}

func (s *Upgrader) Config(ctx context.Context) Config {
	config := Config{Channel: "stable"}
	if s.Settings != nil {
		if raw, ok, err := s.Settings.Get(ctx, configKey); err == nil && ok {
			_ = json.Unmarshal([]byte(raw), &config)
		}
	}
	if !Channels[config.Channel] {
		config.Channel = "stable"
	}
	return config
}

// ValidFeedURL accepts an http(s) address without credentials. Plain HTTP
// is allowed: what it serves is only used after the signature checks out.
func ValidFeedURL(raw string) bool {
	if raw == "" {
		return true
	}
	parsed, err := url.Parse(raw)
	return err == nil && (parsed.Scheme == "https" || parsed.Scheme == "http") && parsed.Host != "" && parsed.User == nil && parsed.RawQuery == "" && parsed.Fragment == ""
}

func (s *Upgrader) SaveConfig(ctx context.Context, config Config) (Config, error) {
	config.FeedURL = strings.TrimRight(strings.TrimSpace(config.FeedURL), "/")
	if !Channels[config.Channel] || !ValidFeedURL(config.FeedURL) || len(config.FeedURL) > 500 {
		return Config{}, ErrFeed
	}
	data, _ := json.Marshal(config)
	if err := s.Settings.SetMany(ctx, map[string]string{configKey: string(data)}); err != nil {
		return Config{}, err
	}
	s.mu.Lock()
	s.latest, s.checkedAt, s.checkErr = nil, nil, ""
	s.mu.Unlock()
	return config, nil
}

func (s *Upgrader) current() string {
	if s.Current != nil {
		return s.Current()
	}
	return ""
}

func (s *Upgrader) keys() ([]ed25519.PublicKey, error) {
	if s.Keys != nil {
		return s.Keys()
	}
	if s.Key != nil {
		key, err := s.Key()
		if err != nil {
			return nil, err
		}
		return []ed25519.PublicKey{key}, nil
	}
	return PublicKeys()
}

// Check reads the channel's feed and verifies it.
func (s *Upgrader) Check(ctx context.Context) View {
	config := s.Config(ctx)
	feed, err := s.fetch(ctx, config)
	now := s.now()
	s.mu.Lock()
	s.latest, s.checkedAt, s.checkErr = feed, &now, ""
	if err != nil {
		s.latest, s.checkErr = nil, err.Error()
	}
	s.mu.Unlock()
	return s.View(ctx)
}

func (s *Upgrader) fetch(ctx context.Context, config Config) (*Feed, error) {
	if config.FeedURL == "" {
		return nil, ErrNoFeed
	}
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, config.FeedURL+"/"+config.Channel+".json", nil)
	if err != nil {
		return nil, err
	}
	response, err := s.client().Do(request)
	if err != nil {
		return nil, fmt.Errorf("cannot reach the update source: %w", err)
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("the update source answered HTTP %d", response.StatusCode)
	}
	var feed Feed
	if err := json.NewDecoder(io.LimitReader(response.Body, 1<<20)).Decode(&feed); err != nil {
		return nil, ErrFeed
	}
	keys, err := s.keys()
	if err != nil {
		return nil, err
	}
	if err := feed.VerifyAny(keys); err != nil {
		return nil, err
	}
	if feed.Channel != config.Channel {
		return nil, fmt.Errorf("%w: it is for the %s channel", ErrFeed, feed.Channel)
	}
	return &feed, nil
}

func (s *Upgrader) View(ctx context.Context) View {
	view := View{Config: s.Config(ctx), Current: s.current()}
	s.mu.Lock()
	view.Latest, view.CheckedAt, view.CheckErr = s.latest, s.checkedAt, s.checkErr
	if s.progress != nil {
		copied := *s.progress
		view.Download = &copied
	}
	s.mu.Unlock()
	view.Available = view.Latest != nil && Newer(view.Latest.Version, view.Current)
	_, err := os.Stat(filepath.Join(s.dir(), "upgrade.request"))
	view.Pending = err == nil
	if data, err := os.ReadFile(filepath.Join(s.dir(), "upgrade-status.json")); err == nil {
		var status Status
		if json.Unmarshal(data, &status) == nil {
			// A unit that said "running" an hour ago was cut off (power,
			// reboot); upgrade.sh's recovery restores the old release.
			if status.State == "running" && s.now().Sub(status.At) > time.Hour {
				status.State, status.Message = "failed", "the upgrade was interrupted; the previous release is restored by the upgrade recovery on the next start"
			}
			view.Last = &status
		}
	}
	_, err = os.Stat(filepath.Join(s.base(), "libexec", "panel-upgrade.sh"))
	view.Installed = err == nil
	return view
}

// Start checks the feed again and fetches the newer release in the
// background; the root unit is asked to install it once the download is
// verified.
func (s *Upgrader) Start(ctx context.Context, user string) error {
	view := s.View(ctx)
	switch {
	case !view.Installed:
		return ErrNotInstall
	case view.Pending || view.Last != nil && view.Last.State == "running" || view.Download != nil && !view.Download.Done && view.Download.Error == "":
		return ErrBusy
	}
	config := s.Config(ctx)
	feed, err := s.fetch(ctx, config)
	if err != nil {
		return err
	}
	if !Newer(feed.Version, s.current()) {
		return ErrUpToDate
	}
	progress := &Progress{Version: feed.Version, Size: feed.Size}
	s.mu.Lock()
	s.progress = progress
	s.mu.Unlock()
	done := make(chan struct{})
	go func() {
		defer close(done)
		err := s.download(context.WithoutCancel(ctx), config, *feed, user, progress)
		s.mu.Lock()
		progress.Done = err == nil
		if err != nil {
			progress.Error = err.Error()
		}
		s.mu.Unlock()
	}()
	s.mu.Lock()
	s.wait = done
	s.mu.Unlock()
	return nil
}

func (s *Upgrader) download(ctx context.Context, config Config, feed Feed, user string, progress *Progress) error {
	source := feed.Package
	if !strings.HasPrefix(source, "http://") && !strings.HasPrefix(source, "https://") {
		source = config.FeedURL + "/" + source
	}
	incoming := filepath.Join(s.dir(), "incoming")
	if err := os.MkdirAll(incoming, 0o750); err != nil {
		return err
	}
	// Only the release being installed is kept.
	if entries, err := os.ReadDir(incoming); err == nil {
		for _, entry := range entries {
			_ = os.Remove(filepath.Join(incoming, entry.Name()))
		}
	}
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, source, nil)
	if err != nil {
		return err
	}
	response, err := s.client().Do(request)
	if err != nil {
		return fmt.Errorf("download failed: %w", err)
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		return fmt.Errorf("download failed: HTTP %d", response.StatusCode)
	}
	packagePath := filepath.Join(incoming, feed.Version+".tar.gz")
	file, err := os.OpenFile(packagePath+".part", os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o640)
	if err != nil {
		return err
	}
	hash := sha256.New()
	counter := &countingWriter{update: func(n int64) {
		s.mu.Lock()
		progress.Bytes = n
		s.mu.Unlock()
	}}
	written, err := io.Copy(io.MultiWriter(file, hash, counter), io.LimitReader(response.Body, feed.Size+1))
	closeErr := file.Close()
	if err == nil {
		err = closeErr
	}
	if err != nil {
		os.Remove(packagePath + ".part")
		return fmt.Errorf("download failed: %w", err)
	}
	if written != feed.Size || !strings.EqualFold(hex.EncodeToString(hash.Sum(nil)), feed.SHA256) {
		os.Remove(packagePath + ".part")
		return errors.New("the downloaded package does not match the signed release")
	}
	if err := os.Rename(packagePath+".part", packagePath); err != nil {
		return err
	}
	feedData, _ := json.Marshal(feed)
	if err := os.WriteFile(filepath.Join(incoming, feed.Version+".json"), feedData, 0o640); err != nil {
		return err
	}
	order, _ := json.Marshal(map[string]any{"version": feed.Version, "user": user, "at": s.now().UTC()})
	temporary := filepath.Join(s.dir(), ".upgrade.request.tmp")
	if err := os.WriteFile(temporary, order, 0o640); err != nil {
		return err
	}
	return os.Rename(temporary, filepath.Join(s.dir(), "upgrade.request"))
}

type countingWriter struct {
	total  int64
	update func(int64)
}

func (w *countingWriter) Write(p []byte) (int, error) {
	w.total += int64(len(p))
	w.update(w.total)
	return len(p), nil
}
