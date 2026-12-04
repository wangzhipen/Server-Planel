package notification

// Web Push (plan P-12): a phone or computer that installed the panel as an
// app, or keeps it open in a browser, registers itself as a "webpush"
// channel and then hears what the other channels hear. Messages are
// encrypted for the device (RFC 8291, aes128gcm) and signed with the
// panel's own VAPID key (RFC 8292); no third-party account is involved.
//
// Browsers only offer push on a page they trust: a real domain with a
// trusted certificate, or localhost. On a self-signed address the page says
// so and nothing is registered.

import (
	"bytes"
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/ecdh"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/hkdf"
	"crypto/rand"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
	"unicode/utf8"
)

const (
	vapidKey = "notify.webpush.vapid"
	// pushSubject is the contact the push services ask for; the panel has
	// no address of its own, so it names itself.
	pushSubject = "mailto:server-panel@localhost.invalid"
	pushTTL     = 24 * 60 * 60
	// maxPushPayload keeps the encrypted record under the 4096 bytes every
	// push service accepts.
	maxPushPayload = 3000
)

// ErrPushGone marks a device whose subscription the push service no longer
// knows (the app was removed or the permission withdrawn).
var ErrPushGone = errors.New("this device no longer accepts push messages; turn push on again on it")

// pushHosts are the push services browsers use. A webpush channel only
// ever posts to one of them, so a forged subscription cannot make the
// panel call an address of someone's choosing.
var pushHosts = []string{
	"fcm.googleapis.com", "android.googleapis.com", // Chrome, Edge on Android, Samsung
	"updates.push.services.mozilla.com", "push.services.mozilla.com", // Firefox
	"web.push.apple.com", // Safari, iOS 16.4+ home-screen apps
	"notify.windows.com", // Edge on Windows
}

func pushHostAllowed(host string) bool {
	host = strings.ToLower(strings.TrimSuffix(host, "."))
	for _, allowed := range pushHosts {
		if host == allowed || strings.HasSuffix(host, "."+allowed) {
			return true
		}
	}
	return false
}

func validatePushEndpoint(raw string) error {
	parsed, err := url.Parse(raw)
	if err != nil || parsed.Scheme != "https" || parsed.User != nil || len(raw) > 1024 || !pushHostAllowed(parsed.Hostname()) {
		return fmt.Errorf("%w: not a browser push address", ErrInvalid)
	}
	if port := parsed.Port(); port != "" && port != "443" {
		return fmt.Errorf("%w: not a browser push address", ErrInvalid)
	}
	return nil
}

// pushKeys reads the device's public key and auth secret, stored together
// as "<p256dh>.<auth>" in base64url.
func pushKeys(secret string) (*ecdh.PublicKey, []byte, error) {
	p256dh, auth, ok := strings.Cut(strings.TrimSpace(secret), ".")
	if !ok {
		return nil, nil, fmt.Errorf("%w: the device's push keys are missing", ErrInvalid)
	}
	publicBytes, err := decodeB64URL(p256dh)
	if err != nil {
		return nil, nil, fmt.Errorf("%w: the device's push key is unreadable", ErrInvalid)
	}
	public, err := ecdh.P256().NewPublicKey(publicBytes)
	if err != nil {
		return nil, nil, fmt.Errorf("%w: the device's push key is not a P-256 key", ErrInvalid)
	}
	authBytes, err := decodeB64URL(auth)
	if err != nil || len(authBytes) != 16 {
		return nil, nil, fmt.Errorf("%w: the device's push auth secret is unreadable", ErrInvalid)
	}
	return public, authBytes, nil
}

func decodeB64URL(value string) ([]byte, error) {
	value = strings.TrimRight(strings.TrimSpace(value), "=")
	value = strings.NewReplacer("+", "-", "/", "_").Replace(value)
	return base64.RawURLEncoding.DecodeString(value)
}

type storedVAPID struct {
	Private string `json:"private"` // sealed PKCS#8, base64
	Public  string `json:"public"`  // uncompressed point, base64url
}

// vapid returns the panel's push signing key, made the first time.
func (c *Channels) vapid(ctx context.Context) (*ecdsa.PrivateKey, string, error) {
	if c == nil || c.Store == nil {
		return nil, "", errChannels
	}
	c.vapidMu.Lock()
	defer c.vapidMu.Unlock()
	raw, ok, err := c.Store.Get(ctx, vapidKey)
	if err != nil {
		return nil, "", err
	}
	if ok && raw != "" {
		var stored storedVAPID
		if json.Unmarshal([]byte(raw), &stored) == nil {
			if der, err := base64.StdEncoding.DecodeString(c.open(stored.Private)); err == nil {
				if parsed, err := x509.ParsePKCS8PrivateKey(der); err == nil {
					if key, ok := parsed.(*ecdsa.PrivateKey); ok {
						return key, stored.Public, nil
					}
				}
			}
		}
		return nil, "", errors.New("the stored push signing key is unreadable")
	}
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return nil, "", err
	}
	der, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		return nil, "", err
	}
	sealed, err := c.seal(base64.StdEncoding.EncodeToString(der))
	if err != nil {
		return nil, "", err
	}
	public, err := vapidPublic(key)
	if err != nil {
		return nil, "", err
	}
	data, _ := json.Marshal(storedVAPID{Private: sealed, Public: public})
	if err := c.Store.SetMany(ctx, map[string]string{vapidKey: string(data)}); err != nil {
		return nil, "", err
	}
	return key, public, nil
}

func vapidPublic(key *ecdsa.PrivateKey) (string, error) {
	public, err := key.PublicKey.ECDH()
	if err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(public.Bytes()), nil
}

// PushPublicKey is the key a browser subscribes with (applicationServerKey).
func (c *Channels) PushPublicKey(ctx context.Context) (string, error) {
	_, public, err := c.vapid(ctx)
	return public, err
}

// PushDevice is one browser's subscription as the page sends it.
type PushDevice struct {
	Name     string   `json:"name"`
	Endpoint string   `json:"endpoint"`
	P256DH   string   `json:"p256dh"`
	Auth     string   `json:"auth"`
	Events   []string `json:"events"`
}

// AddPushDevice keeps a browser's subscription as a webpush channel; the
// same endpoint registered again updates its channel.
func (c *Channels) AddPushDevice(ctx context.Context, device PushDevice) (PublicChannel, error) {
	device.Endpoint = strings.TrimSpace(device.Endpoint)
	if err := validatePushEndpoint(device.Endpoint); err != nil {
		return PublicChannel{}, err
	}
	secret := strings.TrimRight(strings.TrimSpace(device.P256DH), "=") + "." + strings.TrimRight(strings.TrimSpace(device.Auth), "=")
	if _, _, err := pushKeys(secret); err != nil {
		return PublicChannel{}, err
	}
	name := strings.TrimSpace(device.Name)
	if name == "" {
		name = "本机推送 / This device"
	}
	if utf8.RuneCountInString(name) > 40 {
		name = string([]rune(name)[:40])
	}
	events := device.Events
	if len(events) == 0 {
		events = []string{EventAlertFiring, EventAlertResolved, EventTaskFailed, EventSecurity, EventAI}
	}
	current, err := c.load(ctx)
	if err != nil {
		return PublicChannel{}, err
	}
	incoming := make([]Channel, 0, len(current)+1)
	id := ""
	for _, item := range current {
		copy := item
		// Replace keeps stored secrets for blank fields; sending them sealed
		// would seal them twice.
		copy.URL, copy.Secret, copy.SMTPPassword = "", "", ""
		if item.Type == "webpush" && c.open(item.URL) == device.Endpoint {
			id = item.ID
			// A name the person gave it in the channel list stays.
			copy.Enabled, copy.URL, copy.Secret = true, device.Endpoint, secret
			if len(device.Events) > 0 {
				copy.Events = events
			}
		}
		incoming = append(incoming, copy)
	}
	if id == "" {
		incoming = append(incoming, Channel{Type: "webpush", Name: name, Enabled: true, Events: events, URL: device.Endpoint, Secret: secret})
	}
	saved, err := c.Replace(ctx, incoming)
	if err != nil {
		return PublicChannel{}, err
	}
	for _, item := range saved {
		if item.ID == id || id == "" && item.Type == "webpush" && item.Name == name {
			found := item
			if id == "" {
				// The newest channel with this name is the one just added.
				for _, other := range saved {
					if other.Type == "webpush" && other.Name == name {
						found = other
					}
				}
			}
			return found, nil
		}
	}
	return PublicChannel{}, errors.New("the device was not saved")
}

// RemovePushDevice drops the channel of a browser that turned push off.
func (c *Channels) RemovePushDevice(ctx context.Context, endpoint string) error {
	endpoint = strings.TrimSpace(endpoint)
	current, err := c.load(ctx)
	if err != nil {
		return err
	}
	incoming := make([]Channel, 0, len(current))
	removed := false
	for _, item := range current {
		if item.Type == "webpush" && c.open(item.URL) == endpoint {
			removed = true
			continue
		}
		copy := item
		copy.URL, copy.Secret, copy.SMTPPassword = "", "", ""
		incoming = append(incoming, copy)
	}
	if !removed {
		return nil
	}
	_, err = c.Replace(ctx, incoming)
	return err
}

// pushPayload is what the service worker reads.
type pushPayload struct {
	Title string `json:"title"`
	Body  string `json:"body"`
	Level string `json:"level,omitempty"`
	Kind  string `json:"kind,omitempty"`
	// Path opens in the panel when the notification is tapped.
	Path string `json:"path,omitempty"`
	Tag  string `json:"tag,omitempty"`
}

func (c *Channels) sendWebPush(ctx context.Context, item Channel, title string, message Message) error {
	endpoint := c.open(item.URL)
	if err := validatePushEndpoint(endpoint); err != nil {
		return err
	}
	public, auth, err := pushKeys(c.open(item.Secret))
	if err != nil {
		return err
	}
	key, serverPublic, err := c.vapid(ctx)
	if err != nil {
		return err
	}
	payload := pushPayload{Title: truncate(title, 200), Level: message.Level, Kind: message.Kind, Path: panelPath(message), Tag: message.EventID}
	body := message.Text
	for {
		payload.Body = body
		raw, _ := json.Marshal(payload)
		if len(raw) <= maxPushPayload || body == "" {
			break
		}
		body = truncate(body, utf8.RuneCountInString(body)*3/4)
	}
	plain, _ := json.Marshal(payload)
	record, err := encryptPush(plain, public, auth)
	if err != nil {
		return err
	}
	token, err := vapidToken(key, endpoint, time.Now())
	if err != nil {
		return err
	}
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(record))
	if err != nil {
		return errors.New("invalid push address")
	}
	request.Header.Set("Content-Type", "application/octet-stream")
	request.Header.Set("Content-Encoding", "aes128gcm")
	request.Header.Set("TTL", fmt.Sprint(pushTTL))
	request.Header.Set("Authorization", "vapid t="+token+", k="+serverPublic)
	if critical(message.Level) {
		request.Header.Set("Urgency", "high")
	}
	response, err := c.httpClient().Do(request)
	if err != nil {
		return errors.New("could not reach the push service")
	}
	defer response.Body.Close()
	_, _ = io.Copy(io.Discard, io.LimitReader(response.Body, 4096))
	switch {
	case response.StatusCode == http.StatusNotFound || response.StatusCode == http.StatusGone:
		return ErrPushGone
	case response.StatusCode < 200 || response.StatusCode >= 300:
		return fmt.Errorf("push service returned HTTP %d", response.StatusCode)
	}
	return nil
}

// panelPath is where a tapped notification opens: the message's own panel
// path, else the path of its absolute link.
func panelPath(message Message) string {
	if strings.HasPrefix(message.Path, "/") && !strings.HasPrefix(message.Path, "//") {
		return message.Path
	}
	if parsed, err := url.Parse(message.Link); err == nil && parsed.Path != "" {
		path := parsed.EscapedPath()
		if parsed.RawQuery != "" {
			path += "?" + parsed.RawQuery
		}
		if strings.HasPrefix(path, "/") && !strings.HasPrefix(path, "//") {
			return path
		}
	}
	return ""
}

// encryptPush seals plain for one device as a single aes128gcm record
// (RFC 8188 with the key derivation of RFC 8291).
func encryptPush(plain []byte, device *ecdh.PublicKey, auth []byte) ([]byte, error) {
	local, err := ecdh.P256().GenerateKey(rand.Reader)
	if err != nil {
		return nil, err
	}
	shared, err := local.ECDH(device)
	if err != nil {
		return nil, err
	}
	salt := make([]byte, 16)
	if _, err := rand.Read(salt); err != nil {
		return nil, err
	}
	localPublic := local.PublicKey().Bytes()
	cek, nonce, err := pushContentKeys(shared, auth, salt, device.Bytes(), localPublic)
	if err != nil {
		return nil, err
	}
	block, err := aes.NewCipher(cek)
	if err != nil {
		return nil, err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return nil, err
	}
	// One record: the content, then the 0x02 delimiter of a last record.
	sealed := gcm.Seal(nil, nonce, append(append([]byte{}, plain...), 0x02), nil)
	header := make([]byte, 0, 16+4+1+len(localPublic)+len(sealed))
	header = append(header, salt...)
	header = binary.BigEndian.AppendUint32(header, 4096)
	header = append(header, byte(len(localPublic)))
	header = append(header, localPublic...)
	return append(header, sealed...), nil
}

// pushContentKeys derives the content key and nonce (RFC 8291 section 3.4).
func pushContentKeys(shared, auth, salt, devicePublic, serverPublic []byte) ([]byte, []byte, error) {
	info := append(append([]byte("WebPush: info\x00"), devicePublic...), serverPublic...)
	prkKey, err := hkdf.Extract(sha256.New, shared, auth)
	if err != nil {
		return nil, nil, err
	}
	ikm, err := hkdf.Expand(sha256.New, prkKey, string(info), 32)
	if err != nil {
		return nil, nil, err
	}
	prk, err := hkdf.Extract(sha256.New, ikm, salt)
	if err != nil {
		return nil, nil, err
	}
	cek, err := hkdf.Expand(sha256.New, prk, "Content-Encoding: aes128gcm\x00", 16)
	if err != nil {
		return nil, nil, err
	}
	nonce, err := hkdf.Expand(sha256.New, prk, "Content-Encoding: nonce\x00", 12)
	return cek, nonce, err
}

// vapidToken signs the JWT a push service checks (RFC 8292): its audience
// is the push service's origin.
func vapidToken(key *ecdsa.PrivateKey, endpoint string, now time.Time) (string, error) {
	parsed, err := url.Parse(endpoint)
	if err != nil {
		return "", err
	}
	header := base64.RawURLEncoding.EncodeToString([]byte(`{"typ":"JWT","alg":"ES256"}`))
	claims, _ := json.Marshal(map[string]any{"aud": parsed.Scheme + "://" + parsed.Host, "exp": now.Add(12 * time.Hour).Unix(), "sub": pushSubject})
	unsigned := header + "." + base64.RawURLEncoding.EncodeToString(claims)
	digest := sha256.Sum256([]byte(unsigned))
	r, s, err := ecdsa.Sign(rand.Reader, key, digest[:])
	if err != nil {
		return "", err
	}
	signature := make([]byte, 64)
	r.FillBytes(signature[:32])
	s.FillBytes(signature[32:])
	return unsigned + "." + base64.RawURLEncoding.EncodeToString(signature), nil
}
