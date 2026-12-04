package notification

import (
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/ecdh"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"errors"
	"io"
	"math/big"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
)

// browser is the receiving side of a push subscription, as a browser keeps it.
type browser struct {
	key  *ecdh.PrivateKey
	auth []byte
}

func newBrowser(t *testing.T) browser {
	t.Helper()
	key, err := ecdh.P256().GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	auth := make([]byte, 16)
	_, _ = rand.Read(auth)
	return browser{key: key, auth: auth}
}

func (b browser) device(endpoint string) PushDevice {
	return PushDevice{Name: "Joan's phone", Endpoint: endpoint, P256DH: base64.RawURLEncoding.EncodeToString(b.key.PublicKey().Bytes()), Auth: base64.RawURLEncoding.EncodeToString(b.auth)}
}

// open decrypts one aes128gcm record the way a browser does (RFC 8291).
func (b browser) open(t *testing.T, record []byte) pushPayload {
	t.Helper()
	salt, rs, idlen := record[:16], binary.BigEndian.Uint32(record[16:20]), int(record[20])
	if rs != 4096 || idlen != 65 {
		t.Fatalf("record header rs=%d idlen=%d", rs, idlen)
	}
	serverPublic := record[21 : 21+idlen]
	peer, err := ecdh.P256().NewPublicKey(serverPublic)
	if err != nil {
		t.Fatal(err)
	}
	shared, err := b.key.ECDH(peer)
	if err != nil {
		t.Fatal(err)
	}
	cek, nonce, err := pushContentKeys(shared, b.auth, salt, b.key.PublicKey().Bytes(), serverPublic)
	if err != nil {
		t.Fatal(err)
	}
	block, _ := aes.NewCipher(cek)
	gcm, _ := cipher.NewGCM(block)
	plain, err := gcm.Open(nil, nonce, record[21+idlen:], nil)
	if err != nil {
		t.Fatalf("the device cannot decrypt the message: %v", err)
	}
	if plain[len(plain)-1] != 0x02 {
		t.Fatalf("missing last-record delimiter")
	}
	var payload pushPayload
	if err := json.Unmarshal(plain[:len(plain)-1], &payload); err != nil {
		t.Fatal(err)
	}
	return payload
}

// rewrite sends every request to the test server, keeping its URL for checks.
type rewrite struct{ target *url.URL }

func (r rewrite) RoundTrip(request *http.Request) (*http.Response, error) {
	clone := request.Clone(request.Context())
	clone.Header.Set("X-Original-Host", request.URL.Host)
	clone.URL.Scheme, clone.URL.Host = r.target.Scheme, r.target.Host
	return http.DefaultTransport.RoundTrip(clone)
}

func TestWebPushReachesTheDeviceEncryptedAndSigned(t *testing.T) {
	store := &channelSettings{values: map[string]string{}}
	channels := NewChannels(store, reversibleSealer())
	ctx := context.Background()
	phone := newBrowser(t)
	const endpoint = "https://fcm.googleapis.com/fcm/send/abc123"

	publicKey, err := channels.PushPublicKey(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if again, _ := channels.PushPublicKey(ctx); again != publicKey {
		t.Fatal("the signing key must be made once and kept")
	}
	if strings.Contains(store.values[vapidKey], "PRIVATE") || !strings.Contains(store.values[vapidKey], `"private":"sealed:`) {
		t.Fatalf("the private key must be sealed at rest: %s", store.values[vapidKey])
	}

	saved, err := channels.AddPushDevice(ctx, phone.device(endpoint))
	if err != nil {
		t.Fatal(err)
	}
	if saved.Type != "webpush" || !saved.Enabled || !subscribed(saved.Channel, EventAI) || saved.URL != "" || saved.Secret != "" {
		t.Fatalf("saved device = %+v", saved)
	}
	// The same device registered again keeps one channel.
	if _, err := channels.AddPushDevice(ctx, phone.device(endpoint)); err != nil {
		t.Fatal(err)
	}
	if list, _ := channels.List(ctx); len(list) != 1 {
		t.Fatalf("re-registering duplicated the device: %+v", list)
	}

	var got pushPayload
	var authorization, encoding, host, urgency string
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		body, _ := io.ReadAll(request.Body)
		got = phone.open(t, body)
		authorization, encoding, host, urgency = request.Header.Get("Authorization"), request.Header.Get("Content-Encoding"), request.Header.Get("X-Original-Host"), request.Header.Get("Urgency")
		writer.WriteHeader(http.StatusCreated)
	}))
	defer server.Close()
	target, _ := url.Parse(server.URL)
	channels.Client = &http.Client{Transport: rewrite{target}}

	items, _ := channels.load(ctx)
	err = channels.send(ctx, items[0], Message{Kind: EventAI, Level: "critical", Title: "AI 修改等你确认", Text: "systemctl restart nginx", Link: "https://panel.example/ai?waiting=w1"})
	if err != nil {
		t.Fatal(err)
	}
	if encoding != "aes128gcm" || host != "fcm.googleapis.com" || urgency != "high" {
		t.Fatalf("headers: encoding=%q host=%q urgency=%q", encoding, host, urgency)
	}
	if !strings.Contains(got.Title, "AI 修改等你确认") || got.Body != "systemctl restart nginx" || got.Path != "/ai?waiting=w1" || got.Kind != EventAI {
		t.Fatalf("payload = %+v", got)
	}
	checkVAPID(t, authorization, publicKey, "https://fcm.googleapis.com")

	// A device the push service no longer knows says so.
	channels.Client = &http.Client{Transport: rewrite{target}}
	server.Config.Handler = http.HandlerFunc(func(writer http.ResponseWriter, _ *http.Request) { writer.WriteHeader(http.StatusGone) })
	if err := channels.send(ctx, items[0], Message{Title: "x", Text: "y"}); !errors.Is(err, ErrPushGone) {
		t.Fatalf("gone subscription: %v", err)
	}

	if err := channels.RemovePushDevice(ctx, endpoint); err != nil {
		t.Fatal(err)
	}
	if list, _ := channels.List(ctx); len(list) != 0 {
		t.Fatalf("device not removed: %+v", list)
	}
}

func checkVAPID(t *testing.T, header, publicKey, audience string) {
	t.Helper()
	fields := map[string]string{}
	for _, part := range strings.Split(strings.TrimPrefix(header, "vapid "), ",") {
		key, value, _ := strings.Cut(strings.TrimSpace(part), "=")
		fields[key] = value
	}
	if fields["k"] != publicKey {
		t.Fatalf("vapid key %q, want %q", fields["k"], publicKey)
	}
	parts := strings.Split(fields["t"], ".")
	if len(parts) != 3 {
		t.Fatalf("token = %q", fields["t"])
	}
	claims := map[string]any{}
	raw, _ := base64.RawURLEncoding.DecodeString(parts[1])
	_ = json.Unmarshal(raw, &claims)
	if claims["aud"] != audience || !strings.HasPrefix(claims["sub"].(string), "mailto:") {
		t.Fatalf("claims = %v", claims)
	}
	keyBytes, _ := base64.RawURLEncoding.DecodeString(publicKey)
	public, err := ecdsa.ParseUncompressedPublicKey(elliptic.P256(), keyBytes)
	if err != nil {
		t.Fatal(err)
	}
	signature, _ := base64.RawURLEncoding.DecodeString(parts[2])
	digest := sha256.Sum256([]byte(parts[0] + "." + parts[1]))
	if len(signature) != 64 || !ecdsa.Verify(public, digest[:], new(big.Int).SetBytes(signature[:32]), new(big.Int).SetBytes(signature[32:])) {
		t.Fatal("the VAPID signature does not verify")
	}
}

func TestWebPushRefusesAddressesThatAreNotPushServices(t *testing.T) {
	channels := NewChannels(&channelSettings{values: map[string]string{}}, reversibleSealer())
	phone := newBrowser(t)
	for _, endpoint := range []string{"https://169.254.169.254/latest", "http://fcm.googleapis.com/x", "https://evil.example/fcm.googleapis.com", "https://fcm.googleapis.com.evil.example/x", "https://fcm.googleapis.com:8443/x"} {
		if _, err := channels.AddPushDevice(context.Background(), phone.device(endpoint)); !errors.Is(err, ErrInvalid) {
			t.Errorf("%s was accepted: %v", endpoint, err)
		}
	}
	bad := phone.device("https://web.push.apple.com/abc")
	bad.Auth = "short"
	if _, err := channels.AddPushDevice(context.Background(), bad); !errors.Is(err, ErrInvalid) {
		t.Errorf("a bad auth secret was accepted: %v", err)
	}
	if _, err := channels.AddPushDevice(context.Background(), phone.device("https://web.push.apple.com/abc")); err != nil {
		t.Errorf("Apple's push service was refused: %v", err)
	}
}
