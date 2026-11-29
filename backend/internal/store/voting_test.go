package store

import (
	"regexp"
	"testing"
)

func TestGenerateVotingCode(t *testing.T) {
	shape := regexp.MustCompile(`^[0-9A-Za-z]{8}$`)
	seen := map[string]bool{}
	for i := 0; i < 1000; i++ {
		code, err := GenerateVotingCode()
		if err != nil {
			t.Fatalf("GenerateVotingCode: %v", err)
		}
		if !shape.MatchString(code) {
			t.Fatalf("code %q does not match the 8-char base62 shape", code)
		}
		if seen[code] {
			t.Fatalf("duplicate code %q after %d draws", code, i)
		}
		seen[code] = true
	}
}
