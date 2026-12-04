package auth

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
)

const (
	tokenIssuer   = "template7-backend"
	tokenAudience = "template7-api"
)

// signingKeys holds the JWT secrets. New tokens are signed with the current one
// and carry its key id (kid); tokens signed with a previous secret still verify,
// so the secret can be rotated without logging everyone out.
type signingKeys struct {
	currentKid string
	current    []byte
	verify     map[string][]byte // kid -> secret, current included
	// refresh derives refresh token successors (see deriveRefreshSecret)
	refresh []byte
}

func newSigningKeys(current string, previous []string) (signingKeys, error) {
	if len(current) < minJwtSecretLen {
		return signingKeys{}, fmt.Errorf("jwt secret missing or shorter than %d chars", minJwtSecretLen)
	}
	k := signingKeys{
		currentKid: kidOf(current),
		current:    []byte(current),
		verify:     map[string][]byte{kidOf(current): []byte(current)},
		refresh:    hmacSha256([]byte(current), []byte("refresh-rotation-v1")),
	}
	for _, p := range previous {
		if p == "" {
			continue
		}
		if len(p) < minJwtSecretLen {
			return signingKeys{}, fmt.Errorf("previous jwt secret shorter than %d chars", minJwtSecretLen)
		}
		k.verify[kidOf(p)] = []byte(p)
	}
	return k, nil
}

// kidOf names a secret without revealing it.
func kidOf(secret string) string {
	h := sha256.Sum256([]byte(secret))
	return hex.EncodeToString(h[:8])
}

func hmacSha256(key, msg []byte) []byte {
	m := hmac.New(sha256.New, key)
	m.Write(msg)
	return m.Sum(nil)
}
