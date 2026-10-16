package desktopaccounts

import (
	"crypto/rand"
	"crypto/sha256"
	"crypto/sha512"
	"crypto/subtle"
	"hash"
	"strconv"
	"strings"
)

// SHA-crypt ($5$ / $6$, Ulrich Drepper's specification, as used by glibc
// for /etc/shadow). The panel hashes Linux passwords itself so only the hash
// travels to the host, and verifies credentials against the shadow entry.

const cryptAlphabet = "./0123456789ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz"

const defaultRounds = 5000

type shaVariant struct {
	prefix string
	size   int
	new    func() hash.Hash
	order  [][3]int
	tail   []int // indexes of the final group and its character count
}

var sha512Variant = shaVariant{"$6$", 64, sha512.New, [][3]int{{0, 21, 42}, {22, 43, 1}, {44, 2, 23}, {3, 24, 45}, {25, 46, 4}, {47, 5, 26}, {6, 27, 48}, {28, 49, 7}, {50, 8, 29}, {9, 30, 51}, {31, 52, 10}, {53, 11, 32}, {12, 33, 54}, {34, 55, 13}, {56, 14, 35}, {15, 36, 57}, {37, 58, 16}, {59, 17, 38}, {18, 39, 60}, {40, 61, 19}, {62, 20, 41}}, []int{-1, -1, 63, 2}}

var sha256Variant = shaVariant{"$5$", 32, sha256.New, [][3]int{{0, 10, 20}, {21, 1, 11}, {12, 22, 2}, {3, 13, 23}, {24, 4, 14}, {15, 25, 5}, {6, 16, 26}, {27, 7, 17}, {18, 28, 8}, {9, 19, 29}}, []int{-1, 31, 30, 3}}

func encode24(out *strings.Builder, b2, b1, b0 byte, n int) {
	w := uint(b2)<<16 | uint(b1)<<8 | uint(b0)
	for ; n > 0; n-- {
		out.WriteByte(cryptAlphabet[w&0x3f])
		w >>= 6
	}
}

func repeatTo(source []byte, length int) []byte {
	out := make([]byte, 0, length)
	for len(out) < length {
		out = append(out, source[:min(len(source), length-len(out))]...)
	}
	return out
}

func shaCrypt(v shaVariant, password, salt []byte, rounds int, explicitRounds bool) string {
	if len(salt) > 16 {
		salt = salt[:16]
	}
	sum := func(parts ...[]byte) []byte {
		h := v.new()
		for _, part := range parts {
			h.Write(part)
		}
		return h.Sum(nil)
	}
	b := sum(password, salt, password)
	a := v.new()
	a.Write(password)
	a.Write(salt)
	a.Write(repeatTo(b, len(password)))
	for n := len(password); n > 0; n >>= 1 {
		if n&1 != 0 {
			a.Write(b)
		} else {
			a.Write(password)
		}
	}
	digest := a.Sum(nil)
	dp := v.new()
	for range password {
		dp.Write(password)
	}
	pBytes := repeatTo(dp.Sum(nil), len(password))
	ds := v.new()
	for i := 0; i < 16+int(digest[0]); i++ {
		ds.Write(salt)
	}
	sBytes := repeatTo(ds.Sum(nil), len(salt))
	for i := 0; i < rounds; i++ {
		c := v.new()
		if i&1 != 0 {
			c.Write(pBytes)
		} else {
			c.Write(digest)
		}
		if i%3 != 0 {
			c.Write(sBytes)
		}
		if i%7 != 0 {
			c.Write(pBytes)
		}
		if i&1 != 0 {
			c.Write(digest)
		} else {
			c.Write(pBytes)
		}
		digest = c.Sum(nil)
	}
	var out strings.Builder
	out.WriteString(v.prefix)
	if explicitRounds {
		out.WriteString("rounds=" + strconv.Itoa(rounds) + "$")
	}
	out.Write(salt)
	out.WriteByte('$')
	for _, group := range v.order {
		encode24(&out, digest[group[0]], digest[group[1]], digest[group[2]], 4)
	}
	pick := func(index int) byte {
		if index < 0 {
			return 0
		}
		return digest[index]
	}
	encode24(&out, pick(v.tail[0]), pick(v.tail[1]), pick(v.tail[2]), v.tail[3])
	return out.String()
}

// HashPassword returns a $6$ SHA-512 crypt hash with a random salt.
func HashPassword(password string) string {
	raw := make([]byte, 16)
	_, _ = rand.Read(raw)
	salt := make([]byte, 16)
	for i, value := range raw {
		salt[i] = cryptAlphabet[int(value)%len(cryptAlphabet)]
	}
	return shaCrypt(sha512Variant, []byte(password), salt, defaultRounds, false)
}

// VerifyPassword checks password against a $5$ or $6$ crypt hash. ok reports
// whether the scheme is supported (yescrypt and others are not).
func VerifyPassword(password, stored string) (match, ok bool) {
	var v shaVariant
	switch {
	case strings.HasPrefix(stored, "$6$"):
		v = sha512Variant
	case strings.HasPrefix(stored, "$5$"):
		v = sha256Variant
	default:
		return false, false
	}
	rest := stored[3:]
	rounds, explicit := defaultRounds, false
	if value, after, found := strings.Cut(rest, "$"); found && strings.HasPrefix(value, "rounds=") {
		parsed, err := strconv.Atoi(strings.TrimPrefix(value, "rounds="))
		if err != nil {
			return false, false
		}
		rounds, explicit, rest = min(max(parsed, 1000), 999999999), true, after
	}
	salt, _, found := strings.Cut(rest, "$")
	if !found {
		return false, false
	}
	computed := shaCrypt(v, []byte(password), []byte(salt), rounds, explicit)
	return subtle.ConstantTimeCompare([]byte(computed), []byte(stored)) == 1, true
}
