package store

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"fmt"
	"regexp"
	"sort"
	"strings"
	"unicode"

	"github.com/kubemoot/kubemoot/operator/pkg/secretscreen"
)

// Input limits. They bound what one request stores, whatever the caller.
const (
	MaxIDBytes        = 256
	MaxFactBytes      = 8 * 1024
	MaxTurnBytes      = 64 * 1024
	MaxTitleBytes     = 512
	MaxRefBytes       = 256
	MaxAttributes     = 16
	MaxAttrKeyBytes   = 64
	MaxAttrValueBytes = 512
)

var dnsLabel = regexp.MustCompile(`^[a-z0-9]([-a-z0-9]{0,61}[a-z0-9])?$`)

// ValidCrew reports whether name is a crew name: a DNS label. The same rule
// keeps a crew name safe as part of a bucket, stream or subject name.
func ValidCrew(name string) bool { return dnsLabel.MatchString(name) }

// HashPrincipal is the keyed pseudonym of a principal. Empty stays empty.
func HashPrincipal(key []byte, principal string) string {
	if principal == "" {
		return ""
	}
	m := hmac.New(sha256.New, key)
	m.Write([]byte(principal))
	return hex.EncodeToString(m.Sum(nil))[:32]
}

// ValidateScope checks a scope reference.
func ValidateScope(ref ScopeRef) error {
	switch ref.Scope {
	case ScopeMoot:
		if ref.Ref != "" {
			return invalid("the Moot scope takes no reference")
		}
	case ScopeCrew:
		if !ValidCrew(ref.Ref) {
			return invalid("a crew scope needs a crew name (a DNS label)")
		}
	case ScopePerson:
		if ref.Ref == "" || len(ref.Ref) > MaxRefBytes {
			return invalid("a person scope needs a principal of at most 256 bytes")
		}
	default:
		return invalid("unknown scope")
	}
	return nil
}

func invalid(msg string) error { return fmt.Errorf("%w: %s", ErrInvalid, msg) }

// ValidateID checks an id the caller chooses: a conversation id or a fact id.
func ValidateID(id string) error {
	if id == "" || len(id) > MaxIDBytes {
		return invalid("an id is 1 to 256 bytes")
	}
	return nil
}

// ValidateAttributes bounds a fact's labels.
func ValidateAttributes(a map[string]string) error {
	if len(a) > MaxAttributes {
		return invalid("at most 16 attributes")
	}
	for k, v := range a {
		if k == "" || len(k) > MaxAttrKeyBytes || len(v) > MaxAttrValueBytes {
			return invalid("an attribute key is 1 to 64 bytes and its value at most 512")
		}
	}
	return nil
}

// ValidateTurn bounds a turn and its conversation's title.
func ValidateTurn(t Turn) error {
	if len(t.Text) > MaxTurnBytes || t.Role == "" || len(t.Role) > MaxAttrKeyBytes {
		return invalid("a turn has a role and at most 64 KiB of text")
	}
	if t.Crew != "" && !ValidCrew(t.Crew) {
		return invalid("a turn's crew is a DNS label")
	}
	return nil
}

// ValidateClaim bounds the arguments of Claim.
func ValidateClaim(id, owner, title string) error {
	if err := ValidateID(id); err != nil {
		return err
	}
	if owner == "" || len(owner) > MaxRefBytes || len(title) > MaxTitleBytes {
		return invalid("an owner is 1 to 256 bytes and a title at most 512")
	}
	return nil
}

// CheckWrite applies the data rule and the input checks before any backend is
// touched, so the rule is written once. A nil receipt and nil error mean the
// write may proceed; a non-nil receipt is a refusal the caller is told about;
// an error is a malformed request.
//
// The three classes of the data rule:
//  1. Nothing about people persists unless the installer opted in: with
//     People off, person memory and an identified source are refused.
//  2. Facts about the project persist, but never a credential: text shaped
//     like one is refused, and a fact carries the conversation it came from.
//  3. Credentials pass through, telemetry is emitted and audit is content-free:
//     the store holds only keyed hashes of principals.
func CheckWrite(cfg Config, ref ScopeRef, f Fact) (*Receipt, error) {
	if err := validateFact(cfg, ref, f); err != nil {
		return nil, err
	}
	if !cfg.People {
		if ref.Scope == ScopePerson {
			return refuse("person memory needs store.people"), nil
		}
		if f.Source.Principal != "" {
			return refuse("an identified source needs store.people"), nil
		}
	}
	if _, found := secretscreen.Find(factText(f)); found {
		return refuse("the fact looks like a credential"), nil
	}
	return nil, nil
}

func validateFact(cfg Config, ref ScopeRef, f Fact) error {
	if err := ValidateScope(ref); err != nil {
		return err
	}
	if err := ValidateID(f.ID); err != nil {
		return err
	}
	if strings.TrimSpace(f.Text) == "" || len(f.Text) > MaxFactBytes {
		return invalid("a fact has 1 to 8192 bytes of text")
	}
	if err := ValidateAttributes(f.Attributes); err != nil {
		return err
	}
	if f.Vector != nil && len(f.Vector) != cfg.VectorDim {
		return ErrBadVector
	}
	return nil
}

func refuse(reason string) *Receipt { return &Receipt{Status: Rejected, Reason: reason} }

// factText is everything of a fact a credential could hide in.
func factText(f Fact) string {
	var b strings.Builder
	b.WriteString(f.Text)
	keys := make([]string, 0, len(f.Attributes))
	for k := range f.Attributes {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		b.WriteString("\n" + k + ": " + f.Attributes[k])
	}
	return b.String()
}

// Words splits text into lower-case distinct words of three or more characters, sorted.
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

// Handle names a fact for SetVector. Key is the store's own scope key (the
// crew name, or the keyed hash of a person), never a raw principal.
type Handle struct {
	Scope Scope
	Key   string
	ID    string
}

// Encode is the opaque string form of a handle.
func (h Handle) Encode() string {
	return base64.RawURLEncoding.EncodeToString([]byte(string(h.Scope) + "\x00" + h.Key + "\x00" + h.ID))
}

// ParseHandle decodes a handle; anything else is ErrInvalid.
func ParseHandle(s string) (Handle, error) {
	raw, err := base64.RawURLEncoding.DecodeString(s)
	if err != nil {
		return Handle{}, invalid("not a fact handle")
	}
	parts := strings.SplitN(string(raw), "\x00", 3)
	if len(parts) != 3 || parts[2] == "" {
		return Handle{}, invalid("not a fact handle")
	}
	h := Handle{Scope: Scope(parts[0]), Key: parts[1], ID: parts[2]}
	switch h.Scope {
	case ScopeMoot, ScopeCrew, ScopePerson:
		return h, nil
	}
	return Handle{}, invalid("not a fact handle")
}

// SearchText is what word matching reads of a fact: its text and its labels.
func SearchText(text string, attrs map[string]string) string {
	if len(attrs) == 0 {
		return text
	}
	keys := make([]string, 0, len(attrs))
	for k := range attrs {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	var b strings.Builder
	b.WriteString(text)
	for _, k := range keys {
		b.WriteString(" " + k + " " + attrs[k])
	}
	return b.String()
}

// CheckRecall validates a recall before any backend is touched, so both
// backends refuse the same inputs.
func CheckRecall(cfg Config, ref ScopeRef, q RecallQuery) error {
	if err := ValidateScope(ref); err != nil {
		return err
	}
	if len(q.Text) > MaxFactBytes {
		return invalid("a question is at most 8192 bytes")
	}
	if q.Vector != nil && len(q.Vector) != cfg.VectorDim {
		return ErrBadVector
	}
	return nil
}
