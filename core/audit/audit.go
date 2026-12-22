// Package audit records what happened in the admin: who did what, to which
// object, from where, and when.
//
// Rows are written by the admin server (one middleware covers every
// state-changing request, so a new route is audited the moment it is
// registered) and read back through the audit API for the Audit log screen.
// Nothing here renders or authorizes anything: the caller decides who may read
// the log, this package only stores and queries it.
package audit

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"gorm.io/gorm"
)

// Entry is one recorded action.
//
// UserID is nil for an action nobody was signed in for — a failed sign-in, or a
// system action — which is exactly the case the log is most useful for, so the
// attempted identity is kept in Details instead of being dropped.
type Entry struct {
	ID         uint   `gorm:"primarykey" json:"id"`
	UserID     *uint  `gorm:"index" json:"user_id,omitempty"`
	Action     string `gorm:"size:100;not null;index" json:"action"`
	ObjectType string `gorm:"size:100;index" json:"object_type,omitempty"`
	ObjectID   *uint  `json:"object_id,omitempty"`
	// Details is a small JSON object (object title, target account, a short
	// summary). Secrets are never written here: see Store.Record.
	Details string `gorm:"type:text" json:"details,omitempty"`
	// IPAddress is the requesting client address as plain text, so the table
	// works on SQLite and Postgres alike (Postgres INET is not used).
	IPAddress string `gorm:"size:64" json:"ip_address,omitempty"`
	// Status is the HTTP status of the request, so a refused action ("tried to
	// publish, was not allowed") is visible as such rather than looking like a
	// success.
	Status    int       `json:"status,omitempty"`
	CreatedAt time.Time `gorm:"index" json:"created_at"`
}

// TableName pins the table name.
func (Entry) TableName() string { return "audit_log" }

// Action constants. The admin derives most of them from the route it handled
// (see admin/audit.go); these are the ones recorded by hand because no route
// shape describes them.
const (
	ActionLogin         = "login"
	ActionLoginFailed   = "login.failed"
	ActionLogout        = "logout"
	ActionViewForbidden = "access.denied"
)

// Store reads and writes audit entries.
type Store struct {
	db *gorm.DB
}

// NewStore returns an audit store on the given database.
func NewStore(db *gorm.DB) *Store { return &Store{db: db} }

// Migrate creates or updates the audit table.
func Migrate(db *gorm.DB) error {
	if err := db.AutoMigrate(&Entry{}); err != nil {
		return fmt.Errorf("audit: migrating audit_log: %w", err)
	}
	return nil
}

// Record writes one entry. Recording must never undo the action it describes,
// so a nil store or a database failure is returned to the caller, which logs it
// rather than failing the request.
func (s *Store) Record(ctx context.Context, e Entry) error {
	if s == nil || s.db == nil {
		return errors.New("audit: no store")
	}
	if e.Action == "" {
		return errors.New("audit: an entry needs an action")
	}
	if e.CreatedAt.IsZero() {
		e.CreatedAt = time.Now().UTC()
	}
	// Defence in depth: the admin already keeps secrets out of Details, but a
	// value that slips through must not end up in a log anyone with audit:view
	// can read.
	e.Details = scrub(e.Details)
	if err := s.db.WithContext(ctx).Create(&e).Error; err != nil {
		return fmt.Errorf("audit: recording %q: %w", e.Action, err)
	}
	return nil
}

// secretKeys are the JSON keys never stored, matched case-insensitively.
var secretKeys = []string{`"password"`, `"password_hash"`, `"passwordhash"`, `"token"`, `"secret"`, `"session"`}

// scrub returns json with secret-looking keys removed, or "" when the value
// cannot be stored safely.
func scrub(json string) string {
	if strings.TrimSpace(json) == "" {
		return ""
	}
	lower := strings.ToLower(json)
	for _, key := range secretKeys {
		if strings.Contains(lower, key) {
			return `{"redacted":"entry contained a secret and was not stored"}`
		}
	}
	// Keep the column bounded: details are a summary, not a payload.
	const maxLen = 2000
	if len(json) > maxLen {
		return json[:maxLen]
	}
	return json
}

// Filter selects entries. Zero values mean "no filter".
type Filter struct {
	// Query matches the action, object type, details, address and — through
	// ActorsByWord — the account that acted.
	Query string
	// Action is an exact action match ("page.publish").
	Action     string
	ObjectType string
	UserID     uint
	// ActorsByWord lets a searched word match the account that acted: the caller
	// resolves a word (part of an email, say) to account ids and passes them here,
	// keyed by the word in the form QueryWords returns.
	//
	// Per word rather than per query, so "anna publish" finds what Anna published:
	// "anna" matches her rows as an actor while "publish" matches the action, and
	// the entry has to satisfy both. It stays keyed by the caller because this
	// package knows nothing about accounts, which is also what keeps the store
	// usable without a users table.
	ActorsByWord map[string][]uint
	// FailedOnly keeps the refusals (4xx and 5xx rows).
	FailedOnly bool
	// From and To bound CreatedAt. Both are optional; From is inclusive and To
	// is exclusive, so a whole day is expressed as [day, next day) and does not
	// depend on the clock of whoever is reading the log.
	From    time.Time
	To      time.Time
	Page    int
	PerPage int // 0 = no limit
}

// List returns one page of entries, newest first, with the total count for the
// whole filtered set.
func (s *Store) List(ctx context.Context, f Filter) ([]Entry, int64, error) {
	if s == nil || s.db == nil {
		return nil, 0, errors.New("audit: no store")
	}
	q := s.db.WithContext(ctx).Model(&Entry{})
	if f.Action != "" {
		q = q.Where("action = ?", f.Action)
	}
	if f.ObjectType != "" {
		q = q.Where("object_type = ?", f.ObjectType)
	}
	if f.UserID != 0 {
		q = q.Where("user_id = ?", f.UserID)
	}
	if f.FailedOnly {
		q = q.Where("status >= ?", 400)
	}
	if !f.From.IsZero() {
		q = q.Where("created_at >= ?", f.From)
	}
	if !f.To.IsZero() {
		q = q.Where("created_at < ?", f.To) // exclusive: [From, To)
	}
	if f.Query != "" {
		// Word by word, in any order, every word having to match somewhere: "delete
		// group" and "group delete" find the same entries, and so does a word from
		// the action together with one from the details. The words may land in
		// different columns — that is the point — so a value stored as
		// "group.delete" is found by searching "group delete".
		//
		// Each group is parenthesised because GORM joins conditions with AND: an OR
		// left unwrapped would let the rest of a filtered, paged request bind to its
		// last alternative.
		//
		// Who did it is matched through ActorsByWord rather than by reading the
		// users table here: this package stores rows and knows nothing about
		// accounts, which is also what keeps it usable without one.
		for _, word := range QueryWords(f.Query) {
			pattern := likePattern(word)
			cond := `(action LIKE ? ESCAPE '\' OR object_type LIKE ? ESCAPE '\' OR details LIKE ? ESCAPE '\' OR ip_address LIKE ? ESCAPE '\'`
			args := []any{pattern, pattern, pattern, pattern}
			if ids := f.ActorsByWord[word]; len(ids) > 0 {
				cond += " OR user_id IN ?"
				args = append(args, ids)
			}
			cond += ")"
			q = q.Where(cond, args...)
		}
	}

	var total int64
	if err := q.Count(&total).Error; err != nil {
		return nil, 0, fmt.Errorf("audit: counting entries: %w", err)
	}
	if f.PerPage > 0 {
		page := f.Page
		if page < 1 {
			page = 1
		}
		q = q.Offset((page - 1) * f.PerPage).Limit(f.PerPage)
	}
	var out []Entry
	if err := q.Order("created_at DESC, id DESC").Find(&out).Error; err != nil {
		return nil, 0, fmt.Errorf("audit: listing entries: %w", err)
	}
	return out, total, nil
}

// Get returns one entry.
func (s *Store) Get(ctx context.Context, id uint) (*Entry, error) {
	var e Entry
	if err := s.db.WithContext(ctx).First(&e, id).Error; err != nil {
		return nil, err
	}
	return &e, nil
}

// Actions returns the distinct actions recorded, newest first, for the filter
// dropdown on the Audit log screen.
func (s *Store) Actions(ctx context.Context) ([]string, error) {
	if s == nil || s.db == nil {
		return nil, errors.New("audit: no store")
	}
	var rows []struct{ Action string }
	if err := s.db.WithContext(ctx).Model(&Entry{}).Distinct("action").Order("action ASC").Scan(&rows).Error; err != nil {
		return nil, fmt.Errorf("audit: listing actions: %w", err)
	}
	out := make([]string, 0, len(rows))
	for _, r := range rows {
		out = append(out, r.Action)
	}
	return out, nil
}

// Count returns how many entries exist (diagnostics and tests).
func (s *Store) Count(ctx context.Context) (int64, error) {
	var n int64
	if err := s.db.WithContext(ctx).Model(&Entry{}).Count(&n).Error; err != nil {
		return 0, err
	}
	return n, nil
}

// PurgeBefore deletes entries older than cutoff and returns how many went.
func (s *Store) PurgeBefore(ctx context.Context, cutoff time.Time) (int64, error) {
	if s == nil || s.db == nil {
		return 0, errors.New("audit: no store")
	}
	res := s.db.WithContext(ctx).Where("created_at < ?", cutoff).Delete(&Entry{})
	return res.RowsAffected, res.Error
}

// likePattern builds a SQL LIKE substring pattern with % and _ escaped, so a
// literal search term is not treated as wildcards. Pair with ESCAPE '\'.
// QueryWords splits a search into the words it is made of, lowercased, keeping
// each word once: a word repeated cannot match more than it already does. It is
// exported so a caller resolving words to accounts (Filter.ActorsByWord) splits
// the query exactly the way the search does.
func QueryWords(query string) []string {
	fields := strings.Fields(query)
	out := make([]string, 0, len(fields))
	seen := make(map[string]bool, len(fields))
	for _, f := range fields {
		f = strings.ToLower(f)
		if seen[f] {
			continue
		}
		seen[f] = true
		out = append(out, f)
	}
	return out
}

func likePattern(q string) string {
	q = strings.ReplaceAll(q, `\`, `\\`)
	q = strings.ReplaceAll(q, "%", `\%`)
	q = strings.ReplaceAll(q, "_", `\_`)
	return "%" + q + "%"
}
