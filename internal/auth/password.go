// Package auth handles users, passwords, sessions, app passwords and request authentication.
package auth

import (
	"context"
	"runtime"

	"golang.org/x/crypto/bcrypt"
)

// bcryptSlots bounds concurrent bcrypt work so login bursts cannot saturate CPU.
var bcryptSlots = make(chan struct{}, max(2, runtime.GOMAXPROCS(0)))

// HashPassword returns a bcrypt hash.
func HashPassword(pw string) (string, error) {
	bcryptSlots <- struct{}{}
	defer func() { <-bcryptSlots }()
	b, err := bcrypt.GenerateFromPassword([]byte(pw), 10)
	return string(b), err
}

// VerifyPassword checks pw against a bcrypt hash.
func VerifyPassword(hash, pw string) bool {
	bcryptSlots <- struct{}{}
	defer func() { <-bcryptSlots }()
	return verifyPasswordRaw(hash, pw)
}

func verifyPasswordCtx(ctx context.Context, hash, pw string) (bool, error) {
	select {
	case bcryptSlots <- struct{}{}:
		defer func() { <-bcryptSlots }()
	case <-ctx.Done():
		return false, ctx.Err()
	}
	return verifyPasswordRaw(hash, pw), nil
}

func verifyPasswordRaw(hash, pw string) bool {
	if hash == "" {
		// Accounts without a password cost as much as a wrong password, so
		// they cannot be told apart.
		_ = bcrypt.CompareHashAndPassword([]byte(dummyHash), []byte(pw))
		return false
	}
	return bcrypt.CompareHashAndPassword([]byte(hash), []byte(pw)) == nil
}
