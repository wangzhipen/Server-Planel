package ai

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"regexp"
	"sync"
	"time"
)

// Everything the assistant sends to the model (the conversation, and what
// its tools read: logs, configuration files, command output) leaves the
// panel for the provider. By default the panel masks what looks like a
// secret first; an administrator can also hide IP addresses, or switch the
// masking off (delivery plan 2.6).

const privacyKey = "privacy"

// Privacy is the administrator's choice; the zero value is the default
// (secrets masked, addresses kept).
type Privacy struct {
	// SendRaw switches secret masking off.
	SendRaw bool `json:"sendRaw,omitempty"`
	// MaskAddresses also replaces IPv4 addresses with a stable alias.
	MaskAddresses bool `json:"maskAddresses,omitempty"`
}

// PrivacyView is what the settings page shows.
type PrivacyView struct {
	Redact        bool `json:"redact"`
	MaskAddresses bool `json:"maskAddresses"`
}

func (p Privacy) View() PrivacyView {
	return PrivacyView{Redact: !p.SendRaw, MaskAddresses: p.MaskAddresses}
}

type privacyCache struct {
	mu    sync.Mutex
	value Privacy
	at    time.Time
}

func (s *Service) Privacy(ctx context.Context) Privacy {
	var value Privacy
	_ = s.Setting(ctx, privacyKey, &value)
	return value
}

func (s *Service) SetPrivacy(ctx context.Context, view PrivacyView) (PrivacyView, error) {
	value := Privacy{SendRaw: !view.Redact, MaskAddresses: view.MaskAddresses}
	if err := s.SetSetting(ctx, privacyKey, value); err != nil {
		return PrivacyView{}, err
	}
	s.privacy.mu.Lock()
	s.privacy.value, s.privacy.at = value, time.Now()
	s.privacy.mu.Unlock()
	return value.View(), nil
}

// currentPrivacy is read on every provider request; the stored choice is
// looked up at most every 30 seconds.
func (s *Service) currentPrivacy() Privacy {
	s.privacy.mu.Lock()
	defer s.privacy.mu.Unlock()
	if time.Since(s.privacy.at) > 30*time.Second {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		var value Privacy
		if err := s.Setting(ctx, privacyKey, &value); err == nil || s.privacy.at.IsZero() {
			s.privacy.value = value
		}
		cancel()
		s.privacy.at = time.Now()
	}
	return s.privacy.value
}

var (
	privateKeyBlock = regexp.MustCompile(`(?s)-----BEGIN [A-Z ]*PRIVATE KEY-----.*?-----END [A-Z ]*PRIVATE KEY-----`)
	// name = value, name: value and "name": "value" (the text is already
	// decoded from the request JSON, so quotes are plain quotes).
	secretAssignment = regexp.MustCompile(`(?i)\b((?:[a-z0-9_.-]*?)(?:password|passwd|pwd|secret|token|api[_-]?key|access[_-]?key|private[_-]?key|credential)s?)("?\s*[:=]\s*["']?)([^\s"',;&<>]{3,})`)
	bearerToken      = regexp.MustCompile(`(?i)\b(bearer|basic)\s+[A-Za-z0-9._~+/=-]{12,}`)
	urlCredentials   = regexp.MustCompile(`(?i)\b([a-z][a-z0-9+.-]*://[^/\s:@"]+):[^@\s/"]+@`)
	knownTokens      = regexp.MustCompile(`\b(?:AKIA[0-9A-Z]{16}|LTAI[0-9A-Za-z]{12,24}|gh[pousr]_[A-Za-z0-9]{30,}|sk-[A-Za-z0-9_-]{20,}|xox[baprs]-[A-Za-z0-9-]{10,}|eyJ[A-Za-z0-9_-]{8,}\.[A-Za-z0-9_-]{8,}\.[A-Za-z0-9_-]{8,})\b`)
	ipv4Address      = regexp.MustCompile(`\b(?:25[0-5]|2[0-4]\d|1?\d?\d)(?:\.(?:25[0-5]|2[0-4]\d|1?\d?\d)){3}\b`)
)

const hidden = "[hidden]"

// RedactOutbound masks what the choice asks for in text bound for the
// model: secrets, IPv4 addresses, or both. Replacements never contain quotes
// or backslashes, so a JSON body stays valid.
func RedactOutbound(text []byte, choice Privacy) []byte {
	if !choice.SendRaw {
		text = maskSecrets(text)
	}
	if choice.MaskAddresses {
		text = maskAddresses(text)
	}
	return text
}

func maskSecrets(text []byte) []byte {
	text = privateKeyBlock.ReplaceAll(text, []byte("[hidden private key]"))
	text = urlCredentials.ReplaceAll(text, []byte("${1}:"+hidden+"@"))
	text = bearerToken.ReplaceAll(text, []byte("${1} "+hidden))
	text = knownTokens.ReplaceAll(text, []byte(hidden))
	text = secretAssignment.ReplaceAllFunc(text, func(match []byte) []byte {
		parts := secretAssignment.FindSubmatch(match)
		if bytes.Equal(parts[3], []byte(hidden)) || bytes.HasPrefix(parts[3], []byte("[hidden")) {
			return match
		}
		return append(append(append([]byte{}, parts[1]...), parts[2]...), hidden...)
	})
	return text
}

// maskAddresses gives each IPv4 address a stable alias, so the model can
// still tell hosts apart without learning where they are.
func maskAddresses(text []byte) []byte {
	return ipv4Address.ReplaceAllFunc(text, func(match []byte) []byte {
		ip := net.ParseIP(string(match))
		if ip == nil || ip.IsLoopback() || ip.IsUnspecified() {
			return match
		}
		sum := sha256.Sum256(match)
		return []byte("ip-" + hex.EncodeToString(sum[:3]))
	})
}

// redactMessages masks the text of the conversation in a chat request and
// leaves everything else (model, limits, tool definitions) as it was. A body
// that is not a chat request goes out unchanged.
func redactMessages(body []byte, choice Privacy) []byte {
	decoder := json.NewDecoder(bytes.NewReader(body))
	decoder.UseNumber()
	var payload map[string]any
	if decoder.Decode(&payload) != nil {
		return body
	}
	messages, ok := payload["messages"].([]any)
	if !ok {
		return body
	}
	for i, message := range messages {
		messages[i] = redactValue(message, choice, "")
	}
	var out bytes.Buffer
	encoder := json.NewEncoder(&out)
	encoder.SetEscapeHTML(false)
	if encoder.Encode(payload) != nil {
		return body
	}
	return bytes.TrimSuffix(out.Bytes(), []byte{'\n'})
}

// Fields that name or point at things, never free text.
var structuralFields = map[string]bool{"role": true, "type": true, "name": true, "id": true, "tool_call_id": true, "image_url": true, "url": true, "detail": true}

func redactValue(value any, choice Privacy, field string) any {
	switch typed := value.(type) {
	case string:
		if structuralFields[field] {
			return typed
		}
		return string(RedactOutbound([]byte(typed), choice))
	case []any:
		for i := range typed {
			typed[i] = redactValue(typed[i], choice, field)
		}
		return typed
	case map[string]any:
		for key, item := range typed {
			typed[key] = redactValue(item, choice, key)
		}
		return typed
	default:
		return value
	}
}

// redactTransport masks the body of every request to the model.
type redactTransport struct {
	inner   http.RoundTripper
	privacy func() Privacy
}

func (t redactTransport) RoundTrip(request *http.Request) (*http.Response, error) {
	choice := t.privacy()
	if request.Body == nil || choice.SendRaw && !choice.MaskAddresses {
		return t.inner.RoundTrip(request)
	}
	body, err := io.ReadAll(request.Body)
	request.Body.Close()
	if err != nil {
		return nil, err
	}
	body = redactMessages(body, choice)
	clone := request.Clone(request.Context())
	clone.Body = io.NopCloser(bytes.NewReader(body))
	clone.ContentLength = int64(len(body))
	clone.GetBody = func() (io.ReadCloser, error) { return io.NopCloser(bytes.NewReader(body)), nil }
	return t.inner.RoundTrip(clone)
}
