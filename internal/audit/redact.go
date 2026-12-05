package audit

import (
	"regexp"
	"strings"
)

// Placeholder replaces every secret value Redact finds.
const Placeholder = "[REDACTED]"

var sensitiveKey = regexp.MustCompile(`(?i)(password|passwd|pwd|secret|token|credential|api[_-]?key|access[_-]?key|private[_-]?key|\.key$|\.pem$|auth|cert)`)

// SensitiveKey reports a field, key or variable name that looks like it
// holds a credential. Kubernetes objects and generated documents use it.
func SensitiveKey(name string) bool { return sensitiveKey.MatchString(name) }

var (
	// A PEM block, header to footer (or to the end when the footer is cut off).
	pemBlock = regexp.MustCompile(`(?s)-----BEGIN [A-Z0-9 ]*-----.*?(-----END [A-Z0-9 ]*-----|$)`)
	// "Authorization: Bearer x", "Bearer x", "Basic x".
	authScheme = regexp.MustCompile(`(?i)\b(bearer|basic)\s+[A-Za-z0-9._~+/=-]{8,}`)
	// key=value, key: value, "key":"value" where the key names a secret.
	// The key may carry a prefix or suffix (db_password, X-Api-Key, tokenSecret).
	keyValue = regexp.MustCompile(`(?i)("?[A-Za-z0-9_.-]*(?:password|passwd|pwd|token|secret|credential|api[_-]?key|access[_-]?key|private[_-]?key|authorization)[A-Za-z0-9_.-]*"?\s*[:=]\s*)("[^"]*"|'[^']*'|(?:(?:bearer|basic)\s+)?\[REDACTED\]|(?:(?:bearer|basic)\s+)?[^\s,;&}\]'"]+)`)
	// Provider keys such as "sk-…" and GitHub/GitLab tokens.
	providerToken = regexp.MustCompile(`\b(?:sk-[A-Za-z0-9_-]{16,}|gh[pousr]_[A-Za-z0-9]{20,}|glpat-[A-Za-z0-9_-]{20,})`)
	// Userinfo in URLs: scheme://user:pass@host.
	urlUserinfo = regexp.MustCompile(`([a-zA-Z][a-zA-Z0-9+.-]*://[^/\s:@]+:)[^@\s/]+@`)
)

// debianArch holds the architectures dpkg writes after a package name.
var debianArch = map[string]bool{"amd64": true, "arm64": true, "armhf": true, "armel": true, "i386": true, "all": true, "ppc64el": true, "s390x": true, "riscv64": true, "mips64el": true}

// Redact hides secret values in free text while keeping the rest readable,
// so an event that mentions a secret ("Secret db-pass updated") is still
// recorded instead of being dropped. Redacting its own output changes nothing:
// the command ledger signs redacted text that is redacted again on its way.
func Redact(value string) string {
	if value == "" {
		return value
	}
	value = pemBlock.ReplaceAllString(value, Placeholder)
	value = urlUserinfo.ReplaceAllString(value, "${1}"+Placeholder+"@")
	value = keyValue.ReplaceAllStringFunc(value, func(match string) string {
		parts := keyValue.FindStringSubmatch(match)
		if strings.Contains(parts[2], Placeholder) {
			return match
		}
		// A Debian package and its architecture ("libsecret-1-0:amd64",
		// "python3-keyring:all") names no secret.
		if strings.HasSuffix(parts[1], ":") && debianArch[parts[2]] {
			return match
		}
		return parts[1] + Placeholder
	})
	value = authScheme.ReplaceAllString(value, "${1} "+Placeholder)
	value = providerToken.ReplaceAllString(value, Placeholder)
	return value
}
