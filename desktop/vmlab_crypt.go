//go:build windows

package main

import (
	"crypto/rand"
	"crypto/sha512"
	"strconv"
	"strings"
)

// A machine's password is never kept as text: the lab hashes it the way
// Linux stores it in /etc/shadow (SHA-512 crypt, "$6$"), and cloud-init and
// chpasswd take the hash. This is Ulrich Drepper's SHA-crypt specification.

const cryptAlphabet = "./0123456789ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz"

// hashPassword is password as a "$6$" hash with a new random salt.
func hashPassword(password string) string {
	raw := make([]byte, 16)
	_, _ = rand.Read(raw)
	salt := make([]byte, 16)
	for index, value := range raw {
		salt[index] = cryptAlphabet[int(value)%len(cryptAlphabet)]
	}
	return sha512Crypt(password, string(salt), 5000, false)
}

// sha512Crypt hashes key with salt (at most 16 characters are used) over
// rounds; explicitRounds writes "rounds=N$" into the result.
func sha512Crypt(key, salt string, rounds int, explicitRounds bool) string {
	if len(salt) > 16 {
		salt = salt[:16]
	}
	keyBytes, saltBytes := []byte(key), []byte(salt)

	alternate := sha512.New()
	alternate.Write(keyBytes)
	alternate.Write(saltBytes)
	alternate.Write(keyBytes)
	alternateSum := alternate.Sum(nil)

	digest := sha512.New()
	digest.Write(keyBytes)
	digest.Write(saltBytes)
	for remaining := len(keyBytes); remaining > 0; remaining -= 64 {
		digest.Write(alternateSum[:min(remaining, 64)])
	}
	for bits := len(keyBytes); bits > 0; bits >>= 1 {
		if bits&1 != 0 {
			digest.Write(alternateSum)
		} else {
			digest.Write(keyBytes)
		}
	}
	sum := digest.Sum(nil)

	keyDigest := sha512.New()
	for range keyBytes {
		keyDigest.Write(keyBytes)
	}
	keySum := keyDigest.Sum(nil)
	p := make([]byte, 0, len(keyBytes))
	for remaining := len(keyBytes); remaining > 0; remaining -= 64 {
		p = append(p, keySum[:min(remaining, 64)]...)
	}

	saltDigest := sha512.New()
	for range 16 + int(sum[0]) {
		saltDigest.Write(saltBytes)
	}
	saltSum := saltDigest.Sum(nil)
	s := make([]byte, 0, len(saltBytes))
	for remaining := len(saltBytes); remaining > 0; remaining -= 64 {
		s = append(s, saltSum[:min(remaining, 64)]...)
	}

	for round := range rounds {
		step := sha512.New()
		if round&1 != 0 {
			step.Write(p)
		} else {
			step.Write(sum)
		}
		if round%3 != 0 {
			step.Write(s)
		}
		if round%7 != 0 {
			step.Write(p)
		}
		if round&1 != 0 {
			step.Write(sum)
		} else {
			step.Write(p)
		}
		sum = step.Sum(nil)
	}

	var out strings.Builder
	out.WriteString("$6$")
	if explicitRounds {
		out.WriteString("rounds=" + strconv.Itoa(rounds) + "$")
	}
	out.WriteString(salt)
	out.WriteByte('$')
	encode := func(a, b, c byte, count int) {
		value := uint(a)<<16 | uint(b)<<8 | uint(c)
		for range count {
			out.WriteByte(cryptAlphabet[value&0x3f])
			value >>= 6
		}
	}
	order := [][3]int{
		{0, 21, 42}, {22, 43, 1}, {44, 2, 23}, {3, 24, 45}, {25, 46, 4}, {47, 5, 26}, {6, 27, 48},
		{28, 49, 7}, {50, 8, 29}, {9, 30, 51}, {31, 52, 10}, {53, 11, 32}, {12, 33, 54}, {34, 55, 13},
		{56, 14, 35}, {15, 36, 57}, {37, 58, 16}, {59, 17, 38}, {18, 39, 60}, {40, 61, 19}, {62, 20, 41},
	}
	for _, group := range order {
		encode(sum[group[0]], sum[group[1]], sum[group[2]], 4)
	}
	encode(0, 0, sum[63], 2)
	return out.String()
}
