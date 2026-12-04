//go:build windows

package main

import (
	"crypto/ed25519"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/gorilla/websocket"
	"golang.org/x/crypto/ssh"
)

// Emergency SSH (plan C-12): when the panel cannot be reached, the client
// still opens a terminal straight to a host over SSH. The private key is kept
// on this computer only, sealed to this Windows account (DPAPI), and is never
// written out unsealed or sent to a panel. The host's key is remembered on the
// first connection and a later change is refused.

const (
	emergencyPrefix    = "ssh:"
	emergencyFile      = "emergency-ssh.json"
	emergencyMax       = 50
	emergencyKeyLimit  = 16 << 10
	emergencyDialLimit = 15 * time.Second
)

var (
	emergencyIDPattern   = regexp.MustCompile(`^[a-f0-9]{16}$`)
	emergencyUserPattern = regexp.MustCompile(`^[A-Za-z0-9._][A-Za-z0-9._-]{0,63}$`)
	emergencyHostPattern = regexp.MustCompile(`^[A-Za-z0-9.:\[\]-]{1,253}$`)
)

// emergencyEntry is one host the client can reach without the panel. Key is
// the private key sealed with DPAPI; it never leaves this file.
type emergencyEntry struct {
	ID          string    `json:"id"`
	Name        string    `json:"name"`
	Address     string    `json:"address"`
	Port        int       `json:"port"`
	User        string    `json:"user"`
	PublicKey   string    `json:"publicKey"`
	Fingerprint string    `json:"fingerprint,omitempty"` // the host's key, remembered on first use
	Key         []byte    `json:"key,omitempty"`
	CreatedAt   time.Time `json:"createdAt"`
	LastUsedAt  time.Time `json:"lastUsedAt,omitempty"`
}

// public is what a page may see of an entry.
func (e emergencyEntry) public() emergencyEntry {
	e.Key = nil
	return e
}

type emergencyStore struct {
	mu   sync.Mutex
	file string
	// seal and open are DPAPI on Windows; tests replace them.
	seal, open func([]byte) ([]byte, error)
}

var emergencySSH = &emergencyStore{file: filepath.Join(dataDir(), emergencyFile), seal: protectData, open: unprotectData}

func (s *emergencyStore) load() ([]emergencyEntry, error) {
	data, err := os.ReadFile(s.file)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var entries []emergencyEntry
	if err := json.Unmarshal(data, &entries); err != nil {
		return nil, err
	}
	return entries, nil
}

func (s *emergencyStore) write(entries []emergencyEntry) error {
	data, err := json.MarshalIndent(entries, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(s.file), 0o700); err != nil {
		return err
	}
	temp := s.file + ".tmp"
	if err := os.WriteFile(temp, data, 0o600); err != nil {
		return err
	}
	return os.Rename(temp, s.file)
}

func (s *emergencyStore) list() ([]emergencyEntry, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	entries, err := s.load()
	out := make([]emergencyEntry, 0, len(entries))
	for _, entry := range entries {
		out = append(out, entry.public())
	}
	return out, err
}

// emergencyInput is what a page sends to add a host. With no PrivateKey a new
// ed25519 key is made here, and its public half is returned to put on the host.
type emergencyInput struct {
	Name       string `json:"name"`
	Address    string `json:"address"`
	Port       int    `json:"port"`
	User       string `json:"user"`
	PrivateKey string `json:"privateKey"`
	Passphrase string `json:"passphrase"`
}

func validateEmergency(input emergencyInput) (emergencyInput, error) {
	input.Name = strings.TrimSpace(input.Name)
	input.Address = strings.TrimSpace(input.Address)
	input.User = strings.TrimSpace(input.User)
	if input.Port == 0 {
		input.Port = 22
	}
	switch {
	case input.Name == "" || len([]rune(input.Name)) > 60 || strings.ContainsAny(input.Name, "\r\n\t"):
		return input, errors.New("name: 1 to 60 characters")
	case !emergencyHostPattern.MatchString(input.Address):
		return input, errors.New("address: a host name or IP address")
	case input.Port < 1 || input.Port > 65535:
		return input, errors.New("port: 1 to 65535")
	case !emergencyUserPattern.MatchString(input.User):
		return input, errors.New("user: letters, digits, dot, dash or underscore")
	case len(input.PrivateKey) > emergencyKeyLimit:
		return input, errors.New("private key too large")
	}
	return input, nil
}

// emergencyKey returns the private key as OpenSSH PEM and its public line,
// made new or read from what the user pasted.
func emergencyKey(input emergencyInput) (pemBytes []byte, publicLine string, err error) {
	var signer ssh.Signer
	if strings.TrimSpace(input.PrivateKey) == "" {
		_, private, err := ed25519.GenerateKey(rand.Reader)
		if err != nil {
			return nil, "", err
		}
		block, err := ssh.MarshalPrivateKey(private, "server-panel emergency")
		if err != nil {
			return nil, "", err
		}
		pemBytes = pem.EncodeToMemory(block)
		signer, err = ssh.NewSignerFromKey(private)
		if err != nil {
			return nil, "", err
		}
	} else {
		raw := []byte(strings.TrimSpace(input.PrivateKey) + "\n")
		var key any
		if input.Passphrase != "" {
			key, err = ssh.ParseRawPrivateKeyWithPassphrase(raw, []byte(input.Passphrase))
		} else {
			key, err = ssh.ParseRawPrivateKey(raw)
		}
		if err != nil {
			var missing *ssh.PassphraseMissingError
			if errors.As(err, &missing) {
				return nil, "", errors.New("the key has a passphrase: enter it")
			}
			return nil, "", errors.New("not a private key the client can read")
		}
		// Kept without the passphrase: DPAPI is what protects it here.
		block, err := ssh.MarshalPrivateKey(key, "server-panel emergency")
		if err != nil {
			return nil, "", err
		}
		pemBytes = pem.EncodeToMemory(block)
		signer, err = ssh.NewSignerFromKey(key)
		if err != nil {
			return nil, "", err
		}
	}
	return pemBytes, strings.TrimSpace(string(ssh.MarshalAuthorizedKey(signer.PublicKey()))) + " server-panel-emergency", nil
}

func (s *emergencyStore) add(input emergencyInput, now time.Time) (emergencyEntry, error) {
	input, err := validateEmergency(input)
	if err != nil {
		return emergencyEntry{}, err
	}
	pemBytes, publicLine, err := emergencyKey(input)
	if err != nil {
		return emergencyEntry{}, err
	}
	sealed, err := s.seal(pemBytes)
	for index := range pemBytes {
		pemBytes[index] = 0
	}
	if err != nil {
		return emergencyEntry{}, fmt.Errorf("could not protect the key: %w", err)
	}
	id := make([]byte, 8)
	if _, err := rand.Read(id); err != nil {
		return emergencyEntry{}, err
	}
	entry := emergencyEntry{ID: hex.EncodeToString(id), Name: input.Name, Address: input.Address, Port: input.Port, User: input.User, PublicKey: publicLine, Key: sealed, CreatedAt: now.UTC()}
	s.mu.Lock()
	defer s.mu.Unlock()
	entries, err := s.load()
	if err != nil {
		return emergencyEntry{}, err
	}
	if len(entries) >= emergencyMax {
		return emergencyEntry{}, fmt.Errorf("at most %d hosts", emergencyMax)
	}
	if err := s.write(append(entries, entry)); err != nil {
		return emergencyEntry{}, err
	}
	return entry.public(), nil
}

// change edits one entry under the lock; a missing one is an error.
func (s *emergencyStore) change(id string, edit func(*emergencyEntry) bool) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	entries, err := s.load()
	if err != nil {
		return err
	}
	for index := range entries {
		if entries[index].ID == id {
			if edit == nil {
				entries = append(entries[:index], entries[index+1:]...)
			} else if !edit(&entries[index]) {
				return nil
			}
			return s.write(entries)
		}
	}
	return errors.New("no such host")
}

func (s *emergencyStore) get(id string) (emergencyEntry, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	entries, err := s.load()
	if err != nil {
		return emergencyEntry{}, err
	}
	for _, entry := range entries {
		if entry.ID == id {
			return entry, nil
		}
	}
	return emergencyEntry{}, errors.New("no such host")
}

// hostKeyCheck remembers the host's key on first use and refuses a change.
func (s *emergencyStore) hostKeyCheck(entry emergencyEntry, pinned *bool) ssh.HostKeyCallback {
	return func(_ string, _ net.Addr, key ssh.PublicKey) error {
		fingerprint := ssh.FingerprintSHA256(key)
		if entry.Fingerprint == "" {
			*pinned = true
			return s.change(entry.ID, func(stored *emergencyEntry) bool {
				if stored.Fingerprint != "" && stored.Fingerprint != fingerprint {
					return false
				}
				stored.Fingerprint = fingerprint
				return true
			})
		}
		if entry.Fingerprint != fingerprint {
			return fmt.Errorf("host key changed: remembered %s, the host shows %s", entry.Fingerprint, fingerprint)
		}
		return nil
	}
}

func (g *Gateway) serveEmergencySSH(writer http.ResponseWriter, request *http.Request) {
	writer.Header().Set("Cache-Control", "no-store")
	reply := func(value any, err error) {
		writer.Header().Set("Content-Type", "application/json")
		if err != nil {
			writer.WriteHeader(http.StatusBadRequest)
			_ = json.NewEncoder(writer).Encode(map[string]any{"success": false, "error": err.Error()})
			return
		}
		_ = json.NewEncoder(writer).Encode(value)
	}
	id := request.URL.Query().Get("id")
	switch {
	case request.Method == http.MethodGet:
		entries, err := emergencySSH.list()
		reply(map[string]any{"success": true, "entries": entries}, err)
	case request.Method == http.MethodPost && request.URL.Query().Get("action") == "forget":
		if !emergencyIDPattern.MatchString(id) {
			reply(nil, errors.New("no such host"))
			return
		}
		if !g.permit(writer, "emergencySsh", id) {
			return
		}
		reply(map[string]any{"success": true}, emergencySSH.change(id, func(entry *emergencyEntry) bool { entry.Fingerprint = ""; return true }))
	case request.Method == http.MethodPost:
		var input emergencyInput
		if err := json.NewDecoder(io.LimitReader(request.Body, 64<<10)).Decode(&input); err != nil {
			reply(nil, errors.New("bad request"))
			return
		}
		if !g.permit(writer, "emergencySsh", input.User+"@"+input.Address) {
			return
		}
		entry, err := emergencySSH.add(input, time.Now())
		reply(map[string]any{"success": true, "entry": entry}, err)
	case request.Method == http.MethodDelete:
		if !emergencyIDPattern.MatchString(id) {
			reply(nil, errors.New("no such host"))
			return
		}
		if !g.permit(writer, "emergencySsh", id) {
			return
		}
		reply(map[string]any{"success": true}, emergencySSH.change(id, nil))
	default:
		http.Error(writer, "method not allowed", http.StatusMethodNotAllowed)
	}
}

// serveEmergencyTerminal joins a terminal page to an SSH session, in the
// panel terminal's frames.
func (g *Gateway) serveEmergencyTerminal(writer http.ResponseWriter, request *http.Request, id string) {
	page, err := relayUpgrader.Upgrade(writer, request, nil)
	if err != nil {
		return
	}
	defer page.Close()
	send := pageSender(page)
	chinese := strings.HasPrefix(strings.ToLower(request.Header.Get("Accept-Language")), "zh")
	say := func(zh, en string) string {
		if chinese {
			return zh
		}
		return en
	}
	entry, err := emergencySSH.get(id)
	if err != nil {
		_ = send(map[string]any{"type": "error", "error": say("这台应急 SSH 主机已不存在", "This emergency SSH host no longer exists")})
		return
	}
	pemBytes, err := emergencySSH.open(entry.Key)
	if err != nil {
		_ = send(map[string]any{"type": "error", "error": say("无法解开本机保存的密钥（只有保存它的 Windows 账户能用）", "The key kept on this computer cannot be opened (only the Windows account that saved it can use it)")})
		return
	}
	signer, err := ssh.ParsePrivateKey(pemBytes)
	for index := range pemBytes {
		pemBytes[index] = 0
	}
	if err != nil {
		_ = send(map[string]any{"type": "error", "error": say("本机保存的密钥已损坏", "The key kept on this computer is damaged")})
		return
	}
	pinned := false
	config := &ssh.ClientConfig{User: entry.User, Auth: []ssh.AuthMethod{ssh.PublicKeys(signer)}, HostKeyCallback: emergencySSH.hostKeyCheck(entry, &pinned), Timeout: emergencyDialLimit}
	client, err := ssh.Dial("tcp", net.JoinHostPort(strings.Trim(entry.Address, "[]"), strconv.Itoa(entry.Port)), config)
	if err != nil {
		message := err.Error()
		if strings.Contains(message, "host key changed") {
			message = say("主机密钥和上次不一样，已拒绝连接。如果主机重装过，在应急 SSH 里点「重新信任」后再连。", "The host's key is not the one remembered, so the connection was refused. If the host was reinstalled, choose Trust again in Emergency SSH and reconnect.") + " " + message
		} else if strings.Contains(message, "unable to authenticate") {
			message = say("主机拒绝了这把密钥，请确认公钥已加到 ", "The host refused the key; check that the public key is in ") + entry.User + "@" + entry.Address + ":~/.ssh/authorized_keys"
		}
		_ = send(map[string]any{"type": "error", "error": message})
		return
	}
	defer client.Close()
	_ = emergencySSH.change(entry.ID, func(stored *emergencyEntry) bool { stored.LastUsedAt = time.Now().UTC(); return true })
	session, err := client.NewSession()
	if err != nil {
		_ = send(map[string]any{"type": "error", "error": err.Error()})
		return
	}
	defer session.Close()
	if err := session.RequestPty("xterm-256color", 30, 120, ssh.TerminalModes{ssh.ECHO: 1}); err != nil {
		_ = send(map[string]any{"type": "error", "error": err.Error()})
		return
	}
	stdin, _ := session.StdinPipe()
	stdout, _ := session.StdoutPipe()
	stderr, _ := session.StderrPipe()
	if err := session.Shell(); err != nil {
		_ = send(map[string]any{"type": "error", "error": err.Error()})
		return
	}
	_ = send(map[string]any{"type": "opened", "transport": "SSH"})
	if pinned {
		fingerprint := ""
		if stored, err := emergencySSH.get(entry.ID); err == nil {
			fingerprint = stored.Fingerprint
		}
		_ = send(map[string]any{"type": "output", "data": say("\x1b[2m第一次连接，已记住主机密钥 ", "\x1b[2mFirst connection: remembered the host key ") + fingerprint + "\x1b[0m\r\n"})
	}
	pump := func(reader io.Reader, done chan<- struct{}) {
		defer close(done)
		buffer := make([]byte, 32*1024)
		var pending []byte
		for {
			count, err := reader.Read(buffer)
			if count > 0 {
				data, rest := utf8Split(append(pending, buffer[:count]...))
				pending = append([]byte(nil), rest...)
				if len(data) > 0 && send(map[string]any{"type": "output", "data": string(data)}) != nil {
					return
				}
			}
			if err != nil {
				return
			}
		}
	}
	outDone, errDone := make(chan struct{}), make(chan struct{})
	go pump(stdout, outDone)
	go pump(stderr, errDone)
	go func() {
		code := 0
		if err := session.Wait(); err != nil {
			var exit *ssh.ExitError
			if errors.As(err, &exit) {
				code = exit.ExitStatus()
			} else {
				code = -1
			}
		}
		for _, done := range []chan struct{}{outDone, errDone} {
			select {
			case <-done:
			case <-time.After(500 * time.Millisecond):
			}
		}
		_ = send(map[string]any{"type": "exit", "exitCode": code})
		_ = page.Close()
	}()
	// Keep the connection alive through idle firewalls.
	stopKeepAlive := make(chan struct{})
	defer close(stopKeepAlive)
	go func() {
		ticker := time.NewTicker(30 * time.Second)
		defer ticker.Stop()
		for {
			select {
			case <-stopKeepAlive:
				return
			case <-ticker.C:
				_, _, _ = client.SendRequest("keepalive@openssh.com", true, nil)
			}
		}
	}()
	for {
		kind, data, err := page.ReadMessage()
		if err != nil || kind == websocket.CloseMessage {
			return
		}
		var frame struct {
			Type string `json:"type"`
			Data string `json:"data"`
			Cols int    `json:"cols"`
			Rows int    `json:"rows"`
		}
		if json.Unmarshal(data, &frame) != nil {
			continue
		}
		switch frame.Type {
		case "input":
			if _, err := stdin.Write([]byte(frame.Data)); err != nil {
				return
			}
		case "resize":
			if frame.Cols > 0 && frame.Rows > 0 && frame.Cols < 1000 && frame.Rows < 1000 {
				_ = session.WindowChange(frame.Rows, frame.Cols)
			}
		case "ping":
			_ = send(map[string]any{"type": "pong"})
		case "close", "relay-close":
			return
		}
	}
}
