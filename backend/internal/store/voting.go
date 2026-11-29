package store

import (
	"crypto/rand"
	"strings"
)

// votingCodeLength is the length of a voting's short code.
const votingCodeLength = 8

// base62Chars is the alphabet of short codes.
const base62Chars = "0123456789ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz"

// GenerateVotingCode returns a random 8-character base62 code, suitable for
// short links (e.g. /v/Ab3xZ9kQ2m).
func GenerateVotingCode() (string, error) {
	raw := make([]byte, votingCodeLength)
	if _, err := rand.Read(raw); err != nil {
		return "", err
	}
	var b strings.Builder
	b.Grow(votingCodeLength)
	for _, x := range raw {
		b.WriteByte(base62Chars[int(x)%len(base62Chars)])
	}
	return b.String(), nil
}
