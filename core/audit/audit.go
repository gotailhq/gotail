// Package audit stores and queries the admin's audit log: who did what, to which object,
// from where, and when. It does not check who may read the log.
package audit

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"gorm.io/gorm"
)

// Entry is one recorded action. UserID is nil when nobody was signed in, as in a failed
// sign-in; Details then holds the email address that was tried.
type Entry struct {
	ID         uint   `gorm:"primarykey" json:"id"`
	UserID     *uint  `gorm:"index" json:"user_id,omitempty"`
	Action     string `gorm:"size:100;not null;index" json:"action"`
	ObjectType string `gorm:"size:100;index" json:"object_type,omitempty"`
	ObjectID   *uint  `json:"object_id,omitempty"`
	// Details is a small JSON object, as Details builds it. It must not hold secrets.
	Details string `gorm:"type:text" json:"details,omitempty"`
	// IPAddress is text, so that the column works on SQLite and PostgreSQL alike.
	IPAddress string `gorm:"size:64" json:"ip_address,omitempty"`
	// Status is the HTTP status of the request. 400 and above means that it failed.
	Status    int       `json:"status,omitempty"`
	CreatedAt time.Time `gorm:"index" json:"created_at"`
}

// TableName pins the table name.
func (Entry) TableName() string { return "audit_log" }

// Details returns an entry's details: a summary, and whatever else is worth keeping.
func Details(summary string, fields map[string]any) string {
	all := map[string]any{}
	for name, value := range fields {
		all[name] = value
	}
	if summary != "" {
		all["summary"] = summary
	}
	if len(all) == 0 {
		return ""
	}
	var out bytes.Buffer
	enc := json.NewEncoder(&out)
	enc.SetEscapeHTML(false) // or a search for "Q&A" finds nothing
	if err := enc.Encode(all); err != nil {
		return Details(summary, nil)
	}
	return strings.TrimSpace(out.String())
}

// Summary returns the summary in the entry's details.
func (e Entry) Summary() string {
	var d struct{ Summary string }
	_ = json.Unmarshal([]byte(e.Details), &d)
	return d.Summary
}

// Actions the admin records by hand. It derives the others from the route.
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

// Record writes one entry. A caller should log the error rather than fail the action that
// the entry describes.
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
	// A second line of defence: anyone with audit:view can read the log.
	e.Details = scrub(e)
	if err := s.db.WithContext(ctx).Create(&e).Error; err != nil {
		return fmt.Errorf("audit: recording %q: %w", e.Action, err)
	}
	return nil
}

// secretKeys are the JSON keys never stored, matched case-insensitively.
var secretKeys = []string{`"password"`, `"password_hash"`, `"passwordhash"`, `"token"`, `"secret"`, `"session"`}

// scrub replaces details that hold a secret, and cuts long ones.
func scrub(e Entry) string {
	lower := strings.ToLower(e.Details)
	for _, key := range secretKeys {
		if strings.Contains(lower, key) {
			return `{"redacted":"entry contained a secret and was not stored"}`
		}
	}
	const maxLen, maxSummary = 2000, 400
	if len(e.Details) <= maxLen {
		return e.Details
	}
	summary := []rune(e.Summary())
	return Details(string(summary[:min(len(summary), maxSummary)]), map[string]any{"shortened": true})
}

// Filter selects entries. Zero values mean "no filter".
type Filter struct {
	// Query matches the action, object type, details and address, and through
	// ActorsByWord the account that acted.
	Query string
	// Action is an exact action match ("page.publish").
	Action     string
	ObjectType string
	UserID     uint
	// ActorsByWord maps a word of Query, as QueryWords returns it, to the accounts it
	// names, so that a search can match who acted.
	ActorsByWord map[string][]uint
	// FailedOnly keeps the refusals (4xx and 5xx rows).
	FailedOnly bool
	// From is inclusive and To is exclusive.
	From    time.Time
	To      time.Time
	Page    int
	PerPage int // 0 = no limit
}

// List returns one page of entries, newest first, and the total that match the filter.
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
		// Every word must match somewhere, in any order and in any column.
		for _, word := range QueryWords(f.Query) {
			pattern := likePattern(word)
			cond := `(LOWER(action) LIKE ? ESCAPE '\' OR LOWER(object_type) LIKE ? ESCAPE '\' OR LOWER(details) LIKE ? ESCAPE '\' OR ip_address LIKE ? ESCAPE '\'`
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

// Actions returns the distinct recorded actions, sorted by name.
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

// QueryWords splits a search into its lowercased words, each one once. Its words are the
// keys of Filter.ActorsByWord.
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

// likePattern builds a LIKE substring pattern. Pair it with ESCAPE '\'.
func likePattern(q string) string {
	q = strings.ReplaceAll(q, `\`, `\\`)
	q = strings.ReplaceAll(q, "%", `\%`)
	q = strings.ReplaceAll(q, "_", `\_`)
	return "%" + q + "%"
}
