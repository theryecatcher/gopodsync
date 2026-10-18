// Package auth handles users, passwords, sessions, app passwords and request authentication.
package auth

import "golang.org/x/crypto/bcrypt"

// HashPassword returns a bcrypt hash.
func HashPassword(pw string) (string, error) {
	b, err := bcrypt.GenerateFromPassword([]byte(pw), 10)
	return string(b), err
}

// VerifyPassword checks pw against a bcrypt hash.
func VerifyPassword(hash, pw string) bool {
	if hash == "" {
		return false
	}
	return bcrypt.CompareHashAndPassword([]byte(hash), []byte(pw)) == nil
}
