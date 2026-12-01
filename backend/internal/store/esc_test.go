package store

import (
	"errors"
	"fmt"
	"testing"

	"github.com/jackc/pgx/v5/pgconn"
)

// The trigram fallback only runs for queries it can actually help with: no
// tokens means the year-only search already returned every entry of that
// edition, and one short token makes the similarity scan match half the
// catalog.
func TestESCFuzzyEligible(t *testing.T) {
	cases := []struct {
		tokens []string
		want   bool
	}{
		{nil, false},
		{[]string{}, false},
		{[]string{"alcja"}, true},
		{[]string{"alicja", "szemplinska"}, true},
		{[]string{"acz"}, false},
		{[]string{"alicja", "acz"}, false}, // one weak token spoils the scan
		{[]string{"東京タワ"}, true},           // counted in runes, not bytes
		{[]string{"東京"}, false},
	}
	for _, c := range cases {
		if got := escFuzzyEligible(c.tokens); got != c.want {
			t.Errorf("escFuzzyEligible(%q) = %v, want %v", c.tokens, got, c.want)
		}
	}
}

// A database without pg_trgm is not an error the caller can act on, so the
// fallback's precondition failures are recognised (and only those).
func TestESCTrigramUnavailable(t *testing.T) {
	missing := []error{
		&pgconn.PgError{Code: "42883"}, // undefined_function
		&pgconn.PgError{Code: "58P01"}, // undefined_file
		fmt.Errorf("search esc entries (fuzzy): %w", &pgconn.PgError{Code: "42883"}),
	}
	for _, err := range missing {
		if !escTrigramUnavailable(err) {
			t.Errorf("escTrigramUnavailable(%v) = false, want true", err)
		}
	}
	present := []error{
		nil,
		errors.New("boom"),
		&pgconn.PgError{Code: "57014"}, // query_canceled
		&pgconn.PgError{Code: "42P01"}, // undefined_table
	}
	for _, err := range present {
		if escTrigramUnavailable(err) {
			t.Errorf("escTrigramUnavailable(%v) = true, want false", err)
		}
	}
}
