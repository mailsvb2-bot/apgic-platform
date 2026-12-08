package httpapi

import (
	"crypto/hmac"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"strconv"
	"strings"
	"time"
)

const emailLoginProofTTL = 3 * time.Minute

// A short-lived password proof is scoped to the current credential hash.
// It is not a session and cannot authorize any other endpoint.
func (m *clientSessionManager) issueEmailLoginProof(actor, hash string, now time.Time) (string, error) {
	if actor == "" || hash == "" {
		return "", errors.New("missing login identity")
	}
	var nonce [32]byte
	if _, err := rand.Read(nonce[:]); err != nil {
		return "", err
	}
	payload := strconv.FormatInt(now.Add(emailLoginProofTTL).Unix(), 10) + "." + base64.RawURLEncoding.EncodeToString(nonce[:])
	signature := m.sign("email-login-proof-v1:" + actor + ":" + hash + ":" + payload)
	return payload + "." + base64.RawURLEncoding.EncodeToString(signature), nil
}

func (m *clientSessionManager) verifyEmailLoginProof(proof, actor, hash string, now time.Time) bool {
	if actor == "" || hash == "" || len(proof) > 128 {
		return false
	}
	parts := strings.Split(proof, ".")
	if len(parts) != 3 || len(parts[1]) != 43 || len(parts[2]) != 43 {
		return false
	}
	expires, err := strconv.ParseInt(parts[0], 10, 64)
	if err != nil || expires <= now.Unix() || expires > now.Add(emailLoginProofTTL).Unix() {
		return false
	}
	signature, err := base64.RawURLEncoding.DecodeString(parts[2])
	if err != nil {
		return false
	}
	return hmac.Equal(signature, m.sign("email-login-proof-v1:"+actor+":"+hash+":"+parts[0]+"."+parts[1]))
}
