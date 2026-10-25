// Package htpasswd makes Apache "apr1" (MD5-crypt) password hashes, the
// format every nginx reads natively in an auth_basic_user_file.
package htpasswd

import (
	"crypto/md5"
	"crypto/rand"
	"strings"
)

const alphabet = "./0123456789ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz"

// APR1 hashes password with a new random salt.
func APR1(password string) (string, error) {
	salt := make([]byte, 8)
	if _, err := rand.Read(salt); err != nil {
		return "", err
	}
	for index := range salt {
		salt[index] = alphabet[int(salt[index])%len(alphabet)]
	}
	return apr1(password, string(salt)), nil
}

func apr1(password, salt string) string {
	const magic = "$apr1$"
	if len(salt) > 8 {
		salt = salt[:8]
	}
	key := []byte(password)
	alternate := md5.Sum([]byte(password + salt + password))
	context := md5.New()
	context.Write([]byte(password + magic + salt))
	for remaining := len(key); remaining > 0; remaining -= 16 {
		context.Write(alternate[:min(16, remaining)])
	}
	for bits := len(key); bits > 0; bits >>= 1 {
		if bits&1 == 1 {
			context.Write([]byte{0})
		} else {
			context.Write(key[:1])
		}
	}
	sum := context.Sum(nil)
	for round := 0; round < 1000; round++ {
		next := md5.New()
		if round&1 == 1 {
			next.Write(key)
		} else {
			next.Write(sum)
		}
		if round%3 != 0 {
			next.Write([]byte(salt))
		}
		if round%7 != 0 {
			next.Write(key)
		}
		if round&1 == 1 {
			next.Write(sum)
		} else {
			next.Write(key)
		}
		sum = next.Sum(nil)
	}
	var out strings.Builder
	encode := func(a, b, c byte, count int) {
		value := uint(a)<<16 | uint(b)<<8 | uint(c)
		for ; count > 0; count-- {
			out.WriteByte(alphabet[value&0x3f])
			value >>= 6
		}
	}
	encode(sum[0], sum[6], sum[12], 4)
	encode(sum[1], sum[7], sum[13], 4)
	encode(sum[2], sum[8], sum[14], 4)
	encode(sum[3], sum[9], sum[15], 4)
	encode(sum[4], sum[10], sum[5], 4)
	encode(0, 0, sum[11], 2)
	return magic + salt + "$" + out.String()
}
