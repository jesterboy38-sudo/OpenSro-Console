/*
===========================================================================

password.go - console-admin password hashing, standard library only

This project is meant to build with nothing but `go build` against a
plain Go toolchain, even on a machine with no reachable module proxy
(exactly the situation this file was written in). That ruled out
golang.org/x/crypto/bcrypt, so this implements the same idea - a slow,
salted, one-way hash - directly on top of crypto/hmac and crypto/sha256,
which ship with Go itself. This is a standard PBKDF2-HMAC-SHA256
construction (RFC 8018), the same algorithm family bcrypt's main
competitor (scrypt/PBKDF2) uses, just inlined here instead of imported.

If you later vendor golang.org/x/crypto yourself, swapping this for
bcrypt is a drop-in change - HashPassword/VerifyPassword's signatures in
config.go would not need to change, only this file's internals.

===========================================================================
*/
package agentconfig

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"fmt"
	"strconv"
	"strings"
)

const (
	pbkdf2Iterations = 210_000 // OWASP's 2023 minimum recommendation for PBKDF2-HMAC-SHA256
	pbkdf2SaltBytes  = 16
	pbkdf2KeyBytes   = 32
)

// hashPassword returns "pbkdf2-sha256$<iterations>$<salt-b64>$<hash-b64>".
func hashPassword(password string) (string, error) {
	salt := make([]byte, pbkdf2SaltBytes)
	if _, err := rand.Read(salt); err != nil {
		return "", fmt.Errorf("generate salt: %w", err)
	}
	derived := pbkdf2HMACSHA256(password, salt, pbkdf2Iterations, pbkdf2KeyBytes)
	return fmt.Sprintf("pbkdf2-sha256$%d$%s$%s",
		pbkdf2Iterations,
		base64.RawStdEncoding.EncodeToString(salt),
		base64.RawStdEncoding.EncodeToString(derived),
	), nil
}

// verifyPassword re-derives the hash with the stored salt and iteration
// count, and compares in constant time.
func verifyPassword(encoded, password string) bool {
	parts := strings.Split(encoded, "$")
	if len(parts) != 4 || parts[0] != "pbkdf2-sha256" {
		return false
	}
	iterations, err := strconv.Atoi(parts[1])
	if err != nil || iterations <= 0 {
		return false
	}
	salt, err := base64.RawStdEncoding.DecodeString(parts[2])
	if err != nil {
		return false
	}
	want, err := base64.RawStdEncoding.DecodeString(parts[3])
	if err != nil {
		return false
	}
	got := pbkdf2HMACSHA256(password, salt, iterations, len(want))
	return subtle.ConstantTimeCompare(got, want) == 1
}

// pbkdf2HMACSHA256 is RFC 8018's PBKDF2, specialized to HMAC-SHA256 since
// that's the only PRF this project needs.
func pbkdf2HMACSHA256(password string, salt []byte, iterations, keyLen int) []byte {
	prf := hmac.New(sha256.New, []byte(password))
	hashLen := prf.Size()
	blocks := (keyLen + hashLen - 1) / hashLen

	derived := make([]byte, 0, blocks*hashLen)
	for block := 1; block <= blocks; block++ {
		prf.Reset()
		prf.Write(salt)
		prf.Write([]byte{byte(block >> 24), byte(block >> 16), byte(block >> 8), byte(block)})
		u := prf.Sum(nil)
		result := make([]byte, len(u))
		copy(result, u)
		for i := 1; i < iterations; i++ {
			prf.Reset()
			prf.Write(u)
			u = prf.Sum(nil)
			for j := range result {
				result[j] ^= u[j]
			}
		}
		derived = append(derived, result...)
	}
	return derived[:keyLen]
}
