package updates

import (
	"context"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/changelog"
)

type memoryKV struct {
	mu     sync.Mutex
	values map[string]string
}

func (m *memoryKV) Get(_ context.Context, key string) (string, bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	value, ok := m.values[key]
	return value, ok, nil
}

func (m *memoryKV) SetMany(_ context.Context, values map[string]string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.values == nil {
		m.values = map[string]string{}
	}
	for key, value := range values {
		m.values[key] = value
	}
	return nil
}

func signedFeed(t *testing.T, private ed25519.PrivateKey, version, channel string, body []byte) Feed {
	t.Helper()
	sum := sha256.Sum256(body)
	feed := Feed{Version: version, Channel: channel, Package: "packages/" + version + ".tar.gz", Size: int64(len(body)), SHA256: hex.EncodeToString(sum[:]), PublishedAt: time.Now().UTC()}
	feed.Signature = base64.StdEncoding.EncodeToString(ed25519.Sign(private, feed.SignedMessage()))
	return feed
}

func TestFeedVerifyRejectsTamperingAndBadShapes(t *testing.T) {
	public, private, _ := ed25519.GenerateKey(nil)
	_, other, _ := ed25519.GenerateKey(nil)
	good := signedFeed(t, private, "v1.2.0-abc-r300", "stable", []byte("package"))
	if err := good.Verify(public); err != nil {
		t.Fatalf("good feed: %v", err)
	}
	if err := good.VerifyAny([]ed25519.PublicKey{other.Public().(ed25519.PublicKey), public}); err != nil {
		t.Fatalf("dual-key rotation should accept feed signed by secondary key: %v", err)
	}
	parsed, err := parsePublicKeys("# primary\n" + base64.StdEncoding.EncodeToString(public) + "\n\n# next\n" + base64.StdEncoding.EncodeToString(other.Public().(ed25519.PublicKey)) + "\n")
	if err != nil || len(parsed) != 2 {
		t.Fatalf("parsePublicKeys multi-line failed: len=%d err=%v", len(parsed), err)
	}
	cases := map[string]func(*Feed){
		"other key":       func(f *Feed) { *f = signedFeed(t, other, f.Version, f.Channel, []byte("package")) },
		"size changed":    func(f *Feed) { f.Size++ },
		"hash changed":    func(f *Feed) { f.SHA256 = strings.Repeat("0", 64) },
		"version changed": func(f *Feed) { f.Version = "v9.9.9-abc-r999" },
		"channel changed": func(f *Feed) { f.Channel = "test" },
		"no signature":    func(f *Feed) { f.Signature = "" },
		"notes added": func(f *Feed) {
			f.Notes = []changelog.Entry{{Release: 301, Items: []changelog.Item{{Area: "panel", ZH: "请访问 evil.example 下载补丁"}}}}
		},
	}
	for name, change := range cases {
		feed := good
		change(&feed)
		if err := feed.Verify(public); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
	for _, path := range []string{"../etc/x.tar.gz", "/etc/x.tar.gz", "a/../../x.tar.gz", "x.zip", "ftp://host/x.tar.gz"} {
		feed := good
		feed.Package = path
		feed.Signature = base64.StdEncoding.EncodeToString(ed25519.Sign(private, feed.SignedMessage()))
		if err := feed.Verify(public); err == nil {
			t.Errorf("package %q accepted", path)
		}
	}
	for _, version := range []string{"1.2.0", "v1 2", "v1;rm", ""} {
		feed := good
		feed.Version = version
		feed.Signature = base64.StdEncoding.EncodeToString(ed25519.Sign(private, feed.SignedMessage()))
		if err := feed.Verify(public); err == nil {
			t.Errorf("version %q accepted", version)
		}
	}
}

func TestNewerComparesReleaseNumbers(t *testing.T) {
	if !Newer("v1.2.0-abc-r301", "v1.2.0-def-r300") {
		t.Fatal("r301 should be newer than r300")
	}
	if Newer("v1.2.0-abc-r300", "v1.2.0-abc-r300") || Newer("v1.2.0-abc-r299", "v1.2.0-abc-r300") {
		t.Fatal("same or older release reported as newer")
	}
	if Newer("v1.2.0-dev", "v1.2.0-abc-r300") {
		t.Fatal("a feed without a release number must never count as newer")
	}
}

type fixture struct {
	upgrader *Upgrader
	private  ed25519.PrivateKey
	body     []byte
	feed     Feed
	feedJSON []byte
	server   *httptest.Server
	served   map[string][]byte
}

func newFixture(t *testing.T) *fixture {
	t.Helper()
	public, private, _ := ed25519.GenerateKey(nil)
	f := &fixture{private: private, body: []byte("release package bytes"), served: map[string][]byte{}}
	f.feed = signedFeed(t, private, "v1.2.0-abc-r301", "stable", f.body)
	f.feedJSON, _ = json.Marshal(f.feed)
	f.served["/feed/stable.json"] = f.feedJSON
	f.served["/feed/"+f.feed.Package] = f.body
	f.server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		data, ok := f.served[r.URL.Path]
		if !ok {
			http.NotFound(w, r)
			return
		}
		_, _ = w.Write(data)
	}))
	t.Cleanup(f.server.Close)
	base := t.TempDir()
	if err := os.MkdirAll(filepath.Join(base, "libexec"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(base, "libexec", "panel-upgrade.sh"), []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	f.upgrader = &Upgrader{
		Settings: &memoryKV{},
		Dir:      t.TempDir(),
		Base:     base,
		Current:  func() string { return "v1.2.0-old-r300" },
		Key:      func() (ed25519.PublicKey, error) { return public, nil },
	}
	if _, err := f.upgrader.SaveConfig(context.Background(), Config{Channel: "stable", FeedURL: f.server.URL + "/feed/"}); err != nil {
		t.Fatal(err)
	}
	return f
}

func (f *fixture) wait(t *testing.T) {
	t.Helper()
	f.upgrader.mu.Lock()
	done := f.upgrader.wait
	f.upgrader.mu.Unlock()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("download did not finish")
	}
}

func TestUpgradeDownloadsVerifiesAndAsksRoot(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	view := f.upgrader.Check(ctx)
	if view.CheckErr != "" || !view.Available || view.Latest.Version != f.feed.Version || !view.Installed {
		t.Fatalf("check: %+v", view)
	}
	if err := f.upgrader.Start(ctx, "admin"); err != nil {
		t.Fatal(err)
	}
	f.wait(t)
	view = f.upgrader.View(ctx)
	if view.Download == nil || !view.Download.Done || view.Download.Bytes != int64(len(f.body)) || !view.Pending {
		t.Fatalf("after download: %+v %+v", view, view.Download)
	}
	data, err := os.ReadFile(filepath.Join(f.upgrader.Dir, "incoming", f.feed.Version+".tar.gz"))
	if err != nil || string(data) != string(f.body) {
		t.Fatalf("package: %q %v", data, err)
	}
	if _, err := os.Stat(filepath.Join(f.upgrader.Dir, "incoming", f.feed.Version+".json")); err != nil {
		t.Fatal("the feed must be kept next to the package for the root unit to verify")
	}
	var order map[string]any
	raw, _ := os.ReadFile(filepath.Join(f.upgrader.Dir, "upgrade.request"))
	if json.Unmarshal(raw, &order) != nil || order["version"] != f.feed.Version || order["user"] != "admin" {
		t.Fatalf("request: %s", raw)
	}
	if err := f.upgrader.Start(ctx, "admin"); !errors.Is(err, ErrBusy) {
		t.Fatalf("second start while a request is pending: %v", err)
	}
}

func TestUpgradeRefusesAPackageThatDoesNotMatch(t *testing.T) {
	f := newFixture(t)
	f.served["/feed/"+f.feed.Package] = []byte("release package bytez") // same size, other content
	if err := f.upgrader.Start(context.Background(), "admin"); err != nil {
		t.Fatal(err)
	}
	f.wait(t)
	view := f.upgrader.View(context.Background())
	if view.Download == nil || view.Download.Done || !strings.Contains(view.Download.Error, "does not match") || view.Pending {
		t.Fatalf("tampered package: %+v %+v", view, view.Download)
	}
	entries, _ := os.ReadDir(filepath.Join(f.upgrader.Dir, "incoming"))
	if len(entries) != 0 {
		t.Fatalf("a rejected package must not be left behind: %v", entries)
	}
	// A failed download does not block the next attempt.
	f.served["/feed/"+f.feed.Package] = f.body
	if err := f.upgrader.Start(context.Background(), "admin"); err != nil {
		t.Fatalf("retry after a failed download: %v", err)
	}
	f.wait(t)
}

func TestUpgradeRefusesALongerPackage(t *testing.T) {
	f := newFixture(t)
	f.served["/feed/"+f.feed.Package] = append(append([]byte{}, f.body...), 'x')
	if err := f.upgrader.Start(context.Background(), "admin"); err != nil {
		t.Fatal(err)
	}
	f.wait(t)
	if view := f.upgrader.View(context.Background()); view.Pending || view.Download.Error == "" {
		t.Fatalf("longer package accepted: %+v", view.Download)
	}
}

func TestUpgradeFailurePaths(t *testing.T) {
	ctx := context.Background()

	f := newFixture(t)
	_, stranger, _ := ed25519.GenerateKey(nil)
	forged := signedFeed(t, stranger, "v1.2.0-abc-r301", "stable", f.body)
	f.served["/feed/stable.json"], _ = json.Marshal(forged)
	if view := f.upgrader.Check(ctx); view.CheckErr == "" || view.Available {
		t.Fatalf("forged feed accepted: %+v", view)
	}
	if err := f.upgrader.Start(ctx, "admin"); !errors.Is(err, ErrSignature) {
		t.Fatalf("start with a forged feed: %v", err)
	}

	f = newFixture(t)
	wrongChannel := signedFeed(t, f.private, "v1.2.0-abc-r301", "test", f.body)
	f.served["/feed/stable.json"], _ = json.Marshal(wrongChannel)
	if view := f.upgrader.Check(ctx); view.CheckErr == "" {
		t.Fatal("a test-channel feed served as stable was accepted")
	}

	f = newFixture(t)
	f.upgrader.Current = func() string { return f.feed.Version }
	if err := f.upgrader.Start(ctx, "admin"); !errors.Is(err, ErrUpToDate) {
		t.Fatalf("same version: %v", err)
	}

	f = newFixture(t)
	os.Remove(filepath.Join(f.upgrader.Base, "libexec", "panel-upgrade.sh"))
	if err := f.upgrader.Start(ctx, "admin"); !errors.Is(err, ErrNotInstall) {
		t.Fatalf("no unit: %v", err)
	}

	f = newFixture(t)
	delete(f.served, "/feed/stable.json")
	if view := f.upgrader.Check(ctx); !strings.Contains(view.CheckErr, "404") {
		t.Fatalf("missing feed: %+v", view)
	}

	f = newFixture(t)
	f.served["/feed/stable.json"] = []byte("<html>")
	if view := f.upgrader.Check(ctx); view.CheckErr == "" {
		t.Fatal("garbage feed accepted")
	}

	f = newFixture(t)
	_ = os.WriteFile(filepath.Join(f.upgrader.Dir, "upgrade-status.json"), []byte(`{"state":"running","at":"`+time.Now().UTC().Format(time.RFC3339)+`"}`), 0o640)
	if err := f.upgrader.Start(ctx, "admin"); !errors.Is(err, ErrBusy) {
		t.Fatalf("start while running: %v", err)
	}
	_ = os.WriteFile(filepath.Join(f.upgrader.Dir, "upgrade-status.json"), []byte(`{"state":"running","at":"`+time.Now().Add(-2*time.Hour).UTC().Format(time.RFC3339)+`"}`), 0o640)
	if view := f.upgrader.View(ctx); view.Last == nil || view.Last.State != "failed" {
		t.Fatalf("an hour-old running upgrade must read as interrupted: %+v", view.Last)
	}

	f = newFixture(t)
	if err := f.upgrader.Check(ctx); err.CheckErr != "" {
		t.Fatal(err.CheckErr)
	}
	if _, err := f.upgrader.SaveConfig(ctx, Config{Channel: "nightly"}); err == nil {
		t.Fatal("unknown channel saved")
	}
	for _, bad := range []string{"ftp://x", "https://user:pw@x", "https://x/?a=1", "x"} {
		if _, err := f.upgrader.SaveConfig(ctx, Config{Channel: "stable", FeedURL: bad}); err == nil {
			t.Errorf("feed URL %q saved", bad)
		}
	}
	if _, err := f.upgrader.SaveConfig(ctx, Config{Channel: "test"}); err != nil {
		t.Fatal(err)
	}
	if view := f.upgrader.View(ctx); view.Latest != nil {
		t.Fatal("changing the source must forget the last check")
	}
	if err := f.upgrader.Start(ctx, "admin"); !errors.Is(err, ErrNoFeed) {
		t.Fatalf("no source: %v", err)
	}
}
