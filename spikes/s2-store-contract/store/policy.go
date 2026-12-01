package store

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"sort"
	"strings"
	"unicode"
)

// HashPrincipal is the keyed pseudonym of a principal. Empty stays empty.
func HashPrincipal(key []byte, principal string) string {
	if principal == "" {
		return ""
	}
	m := hmac.New(sha256.New, key)
	m.Write([]byte(principal))
	return hex.EncodeToString(m.Sum(nil))[:32]
}

// CheckWrite applies the data rule and the vector check before any backend is
// touched, so the rule is written once. A nil receipt and nil error mean the
// write may proceed.
func CheckWrite(cfg Config, ref ScopeRef, f Fact) (*Receipt, error) {
	if f.Vector != nil && len(f.Vector) != cfg.VectorDim {
		return nil, ErrBadVector
	}
	if !cfg.People {
		if ref.Scope == ScopePerson {
			return &Receipt{Status: Rejected, Reason: "person memory needs store.people"}, nil
		}
		if f.Source.Principal != "" {
			return &Receipt{Status: Rejected, Reason: "identified source needs store.people"}, nil
		}
	}
	return nil, nil
}

// Words splits text into lower-case distinct words of three or more letters.
func Words(s string) []string {
	seen := map[string]bool{}
	for _, w := range strings.FieldsFunc(strings.ToLower(s), func(r rune) bool {
		return !unicode.IsLetter(r) && !unicode.IsDigit(r)
	}) {
		if len(w) >= 3 {
			seen[w] = true
		}
	}
	out := make([]string, 0, len(seen))
	for w := range seen {
		out = append(out, w)
	}
	sort.Strings(out)
	return out
}

// Overlap is the share of the query's words found in text.
func Overlap(query []string, text string) float64 {
	if len(query) == 0 {
		return 0
	}
	have := map[string]bool{}
	for _, w := range Words(text) {
		have[w] = true
	}
	n := 0
	for _, w := range query {
		if have[w] {
			n++
		}
	}
	return float64(n) / float64(len(query))
}
