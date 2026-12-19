package updates

import (
	"crypto/ed25519"
	"crypto/sha256"
	_ "embed"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"regexp"
	"strings"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/changelog"
)

// A release feed is one small JSON file per channel (stable.json, test.json)
// next to the packages it names. The release machine signs it with the same
// Ed25519 key as the Windows client's updates, under its own message prefix,
// so a feed is trusted wherever it is hosted: the panel checks the signature
// with the public key built into it, and the root upgrade unit checks it again
// before anything is installed (delivery plan 2.2).

//go:embed release_public_key.txt
var releasePublicKey string

// PublicKey is the primary key every feed is signed with.
func PublicKey() (ed25519.PublicKey, error) {
	keys, err := PublicKeys()
	if err != nil {
		return nil, err
	}
	return keys[0], nil
}

// PublicKeys returns all trusted release signing keys embedded in
// release_public_key.txt (one base64-encoded Ed25519 public key per line,
// ignoring blank lines and '#' comments). Supporting multiple keys allows
// smooth key rotation without breaking already-installed panels.
func PublicKeys() ([]ed25519.PublicKey, error) {
	return parsePublicKeys(releasePublicKey)
}

func parsePublicKeys(text string) ([]ed25519.PublicKey, error) {
	var keys []ed25519.PublicKey
	for _, rawLine := range strings.Split(text, "\n") {
		line := strings.TrimSpace(rawLine)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		raw, err := base64.StdEncoding.DecodeString(line)
		if err != nil || len(raw) != ed25519.PublicKeySize {
			return nil, errors.New("the built-in release key is unusable")
		}
		keys = append(keys, ed25519.PublicKey(raw))
	}
	if len(keys) == 0 {
		return nil, errors.New("the built-in release key is unusable")
	}
	return keys, nil
}

var (
	ErrSignature = errors.New("the release feed is not signed by the release key")
	ErrFeed      = errors.New("the release feed is not usable")
	versionShape = regexp.MustCompile(`^v[0-9A-Za-z.+-]{1,80}$`)
	packageShape = regexp.MustCompile(`^[A-Za-z0-9._/-]{1,200}\.tar\.gz$`)
)

// Channels a panel can follow.
var Channels = map[string]bool{"stable": true, "test": true}

// Feed is one channel's newest release.
type Feed struct {
	Version     string            `json:"version"`
	Channel     string            `json:"channel"`
	Package     string            `json:"package"` // path relative to the feed, or an absolute URL
	Size        int64             `json:"size"`
	SHA256      string            `json:"sha256"`
	PublishedAt time.Time         `json:"publishedAt"`
	Notes       []changelog.Entry `json:"notes,omitempty"`
	Signature   string            `json:"signature"`
}

// SignedMessage is what the signature covers: everything that decides what
// gets installed, and the release notes administrators read before
// upgrading (as a hash, so a feed fetched over plain HTTP cannot put words
// in the publisher's mouth).
func (f Feed) SignedMessage() []byte {
	notes := ""
	if len(f.Notes) > 0 {
		data, _ := json.Marshal(f.Notes)
		sum := sha256.Sum256(data)
		notes = hex.EncodeToString(sum[:])
	}
	return []byte(fmt.Sprintf("server-panel-release\n%s\n%s\n%s\n%s\n%d\n%s\n", f.Version, f.Channel, f.Package, strings.ToLower(f.SHA256), f.Size, notes))
}

// Verify checks the feed's shape and signature against one trusted key.
func (f Feed) Verify(key ed25519.PublicKey) error {
	return f.VerifyAny([]ed25519.PublicKey{key})
}

// VerifyAny checks the feed's shape and verifies its signature against any
// trusted key in keys (enabling dual-key rotation windows).
func (f Feed) VerifyAny(keys []ed25519.PublicKey) error {
	if !versionShape.MatchString(f.Version) || !Channels[f.Channel] || f.Size <= 0 || f.Size > MaxPackage || len(f.SHA256) != 64 || strings.Trim(strings.ToLower(f.SHA256), "0123456789abcdef") != "" {
		return ErrFeed
	}
	if !strings.HasPrefix(f.Package, "https://") && !strings.HasPrefix(f.Package, "http://") && (!packageShape.MatchString(f.Package) || strings.Contains(f.Package, "..") || strings.HasPrefix(f.Package, "/")) {
		return ErrFeed
	}
	signature, err := base64.StdEncoding.DecodeString(f.Signature)
	if err != nil || len(keys) == 0 {
		return ErrSignature
	}
	msg := f.SignedMessage()
	for _, key := range keys {
		if len(key) == ed25519.PublicKeySize && ed25519.Verify(key, msg, signature) {
			return nil
		}
	}
	return ErrSignature
}

// MaxPackage bounds a download (a release package is well under 200 MB).
const MaxPackage = 1 << 30

// Newer reports whether the feed's release comes after the running one, by
// release number (v1.1.0-16fd5c87-r325 is release 325).
func Newer(feed, current string) bool {
	return changelog.ReleaseOf(feed) > changelog.ReleaseOf(current)
}

// VerifyPackage is the root unit's check (server-panelctl release-verify):
// the feed must carry the release key's signature, the package must be the
// one it signs, and, when current is known, it must be a newer release, so a
// compromised panel cannot downgrade to an older signed release.
func VerifyPackage(key ed25519.PublicKey, feedPath, packagePath, current string) (Feed, error) {
	return VerifyPackageWithKeys([]ed25519.PublicKey{key}, feedPath, packagePath, current)
}

// VerifyPackageWithKeys is the multi-key variant of VerifyPackage used during
// key rotation windows.
func VerifyPackageWithKeys(keys []ed25519.PublicKey, feedPath, packagePath, current string) (Feed, error) {
	data, err := os.ReadFile(feedPath)
	if err != nil {
		return Feed{}, err
	}
	var feed Feed
	if err := json.Unmarshal(data, &feed); err != nil {
		return Feed{}, ErrFeed
	}
	if err := feed.VerifyAny(keys); err != nil {
		return Feed{}, err
	}
	if current != "" && !Newer(feed.Version, current) {
		return Feed{}, fmt.Errorf("%s is not newer than the running %s", feed.Version, current)
	}
	file, err := os.Open(packagePath)
	if err != nil {
		return Feed{}, err
	}
	defer file.Close()
	hash := sha256.New()
	size, err := io.Copy(hash, io.LimitReader(file, MaxPackage+1))
	if err != nil {
		return Feed{}, err
	}
	if size != feed.Size || !strings.EqualFold(hex.EncodeToString(hash.Sum(nil)), feed.SHA256) {
		return Feed{}, errors.New("the package does not match the signed release")
	}
	return feed, nil
}
