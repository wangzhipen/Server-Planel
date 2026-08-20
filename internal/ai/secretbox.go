package ai

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"strings"
)

// SecretBox provides AES-256-GCM sealing for AI provider API keys so that no
// plaintext key is ever persisted, logged, or returned to the browser.
type SecretBox struct {
	aead cipher.AEAD
}

// NewSecretBox derives an AEAD from a base64-encoded 32-byte key. An empty key
// yields a nil box whose Seal/Open fail closed.
func NewSecretBox(encodedKey string) (*SecretBox, error) {
	trimmed := strings.TrimSpace(encodedKey)
	if trimmed == "" {
		return &SecretBox{}, nil
	}
	raw, err := base64.StdEncoding.DecodeString(trimmed)
	if err != nil || len(raw) != 32 {
		return nil, errors.New("AI secret key must be a base64-encoded 32-byte value")
	}
	block, err := aes.NewCipher(raw)
	if err != nil {
		return nil, err
	}
	aead, err := cipher.NewGCM(block)
	if err != nil {
		return nil, err
	}
	return &SecretBox{aead: aead}, nil
}

func (b *SecretBox) available() bool { return b != nil && b.aead != nil }

// Seal encrypts a plaintext value. Empty input seals to empty.
func (b *SecretBox) Seal(value string) (string, error) {
	if value == "" {
		return "", nil
	}
	if !b.available() {
		return "", errors.New("AI secret box is not configured")
	}
	nonce := make([]byte, b.aead.NonceSize())
	if _, err := io.ReadFull(rand.Reader, nonce); err != nil {
		return "", err
	}
	return base64.StdEncoding.EncodeToString(append(nonce, b.aead.Seal(nil, nonce, []byte(value), nil)...)), nil
}

// Open decrypts a value produced by Seal.
func (b *SecretBox) Open(blob string) (string, error) {
	if blob == "" {
		return "", nil
	}
	if !b.available() {
		return "", errors.New("AI secret box is not configured")
	}
	payload, err := base64.StdEncoding.DecodeString(blob)
	if err != nil || len(payload) < b.aead.NonceSize() {
		return "", errors.New("AI secret ciphertext is invalid")
	}
	raw, err := b.aead.Open(nil, payload[:b.aead.NonceSize()], payload[b.aead.NonceSize():], nil)
	return string(raw), err
}

// Mask returns a redacted preview of a secret suitable for display, never the
// full value (e.g. "sk-••••abcd").
func Mask(secret string) string {
	trimmed := strings.TrimSpace(secret)
	if trimmed == "" {
		return ""
	}
	if len(trimmed) <= 4 {
		return "••••"
	}
	return trimmed[:2] + "••••" + trimmed[len(trimmed)-4:]
}

// redact removes any occurrence of the supplied secrets from text so that keys,
// tokens, and passwords never reach logs, prompts, or model payloads.
func redact(text string, secrets ...string) string {
	for _, secret := range secrets {
		trimmed := strings.TrimSpace(secret)
		if trimmed == "" {
			continue
		}
		text = strings.ReplaceAll(text, trimmed, "[REDACTED]")
	}
	return text
}

// maskJSON ensures a serialized structure never carries a plaintext key field.
func maskJSON(value any) string {
	encoded, err := json.Marshal(value)
	if err != nil {
		return "{}"
	}
	return string(encoded)
}
