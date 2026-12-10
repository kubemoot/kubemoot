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

// ValidCrew reports whether name is a crew name: a DNS label.
func ValidCrew(name string) bool { return dnsLabel.MatchString(name) }

var dnsSubdomain = regexp.MustCompile(`^[a-z0-9]([-a-z0-9.]{0,251}[a-z0-9])?$`)

// TrialRef is the reference of a trial scope: the crew that owns the trial, a dot, and the CrewFitness
// name. A crew name is a DNS label and holds no dot, so the first dot splits the two. The owner is part
// of the scope's name, so a crew's runtime that names another crew's CrewFitness reaches a scope of its
// own and never the other crew's.
func TrialRef(crew, fitness string) string { return crew + "." + fitness }

// TrialCrew is the crew that owns a trial scope reference, "" when ref is not a well-formed one.
func TrialCrew(ref string) string {
	crew, fitness, ok := strings.Cut(ref, ".")
	if !ok || !ValidCrew(crew) || !dnsSubdomain.MatchString(fitness) || len(ref) > MaxRefBytes {
		return ""
	}
	return crew
}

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
	case ScopeTrial:
		if TrialCrew(ref.Ref) == "" {
			return invalid("a trial scope needs the owning crew and the CrewFitness name (TrialRef)")
		}
	default:
		return invalid("unknown scope")
	}
	return nil
}

// ScopeObject names a scope in an audit entry: scope.moot, scope.crew.<name>,
// scope.trial.<crew>.<fitness> or scope.person. A person is never named here: the entry's principal field holds
// the keyed hash.
func ScopeObject(ref ScopeRef) string {
	if ref.Scope == ScopeCrew {
		return "scope.crew." + ref.Ref
	}
	if ref.Scope == ScopeTrial {
		return "scope.trial." + ref.Ref
	}
	return "scope." + string(ref.Scope)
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
	if !f.Mode.Valid() {
		return invalid("a write mode is add or edit, or none")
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
	return validateSource(ref, f.Source)
}

// validateSource requires a Moot or crew fact to name the conversation it came
// from: the data rule's tag, and the only way erasure by conversation can reach
// it. A person's own fact is reached through the person, so it needs none.
func validateSource(ref ScopeRef, src Source) error {
	if len(src.Principal) > MaxRefBytes {
		return invalid("a source principal is at most 256 bytes")
	}
	if ref.Scope == ScopePerson {
		return nil
	}
	if err := ValidateID(src.ConversationID); err != nil {
		return invalid("a Moot or crew fact names the conversation it came from")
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

// Handle names a fact for SetVector. Key is the scope's own identifier (the
// crew name, or the keyed hash of a person), never a raw principal. Callers
// treat the encoded handle as opaque.
type Handle struct {
	Scope Scope
	Key   string
	ID    string
}

// Encode is the opaque string form of a handle.
func (h Handle) Encode() string {
	return base64.RawURLEncoding.EncodeToString([]byte(string(h.Scope) + "\x00" + h.Key + "\x00" + h.ID))
}

// errNotHandle is the reason ParseHandle gives for any string that is not a fact handle.
const errNotHandle = "not a fact handle"

// ParseHandle decodes a handle; anything else is ErrInvalid.
func ParseHandle(s string) (Handle, error) {
	raw, err := base64.RawURLEncoding.DecodeString(s)
	if err != nil {
		return Handle{}, invalid(errNotHandle)
	}
	parts := strings.SplitN(string(raw), "\x00", 3)
	if len(parts) != 3 || parts[2] == "" {
		return Handle{}, invalid(errNotHandle)
	}
	h := Handle{Scope: Scope(parts[0]), Key: parts[1], ID: parts[2]}
	if !validHandleKey(h) || len(h.ID) > MaxIDBytes {
		return Handle{}, invalid(errNotHandle)
	}
	return h, nil
}

var personKey = regexp.MustCompile(`^[0-9a-f]{32}$`)

// validHandleKey checks the key against what Unembedded issues: no key for the
// Moot, a crew name, or a keyed hash.
func validHandleKey(h Handle) bool {
	switch h.Scope {
	case ScopeMoot:
		return h.Key == ""
	case ScopeCrew:
		return ValidCrew(h.Key)
	case ScopePerson:
		return personKey.MatchString(h.Key)
	case ScopeTrial:
		// A backend names a trial by the reference or by a keyed token of it.
		return TrialCrew(h.Key) != "" || personKey.MatchString(h.Key)
	}
	return false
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

// Guard is CheckWrite in the shape a backend's Write wants: when done is true,
// the write is over and the receipt and error are its answer.
func Guard(cfg Config, ref ScopeRef, f Fact) (rc Receipt, done bool, err error) {
	refusal, err := CheckWrite(cfg, ref, f)
	if err != nil {
		return Receipt{}, true, err
	}
	if refusal != nil {
		return *refusal, true, nil
	}
	return Receipt{}, false, nil
}

// MaxAuditObjects and MaxAuditObjectBytes bound an audit entry.
const (
	MaxAuditObjects     = 32
	MaxAuditObjectBytes = 256
)

var auditAction = regexp.MustCompile(`^[a-z0-9][a-z0-9._-]{0,63}$`)

// CheckAudit keeps the audit trail content-free: an entry is an action name and
// ids, nothing a person wrote. Audit is the one record that cannot be erased, so
// it is checked before it is written: no whitespace or control characters, no
// more than 32 objects of 256 bytes, nothing shaped like a credential.
func CheckAudit(e AuditEntry) error {
	if !auditAction.MatchString(e.Action) {
		return invalid("an audit action is a lower-case name such as crew.form")
	}
	if len(e.Principal) > MaxRefBytes || len(e.Objects) > MaxAuditObjects {
		return invalid("an audit entry has at most 32 objects")
	}
	for _, o := range e.Objects {
		if o == "" || len(o) > MaxAuditObjectBytes || strings.IndexFunc(o, notIDChar) >= 0 {
			return invalid("an audit object is an id of printable characters without spaces")
		}
	}
	if _, found := secretscreen.Find(strings.Join(e.Objects, " ")); found {
		return invalid("an audit object looks like a credential")
	}
	return nil
}

func notIDChar(r rune) bool { return r < 0x21 || r > 0x7e }

// CheckFitness validates a fitness row.
func CheckFitness(f FitnessScore) error {
	if !ValidCrew(f.Crew) || f.RunID == "" || f.Scenario == "" || len(f.RunID) > MaxIDBytes ||
		len(f.Scenario) > MaxIDBytes || len(f.Suite) > MaxIDBytes {
		return ErrInvalid
	}
	return nil
}

// SortExport orders an export oldest first, by id among equal times, so two
// backends answer in one order.
func SortExport(facts []StoredFact) {
	sort.Slice(facts, func(i, j int) bool {
		if !facts[i].CreatedAt.Equal(facts[j].CreatedAt) {
			return facts[i].CreatedAt.Before(facts[j].CreatedAt)
		}
		return facts[i].ID < facts[j].ID
	})
}
