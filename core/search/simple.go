package search

import (
	"context"
	"fmt"
	"sort"
	"strings"
	"time"
	"unicode/utf8"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"github.com/gotailhq/gotail/internal/lookup"
	"github.com/gotailhq/gotail/internal/txctx"
)

// ContentIndex is the table of searchable text, with one row per object.
type ContentIndex struct {
	ID          uint   `gorm:"primarykey"`
	ContentType string `gorm:"uniqueIndex:idx_content_index_object;not null"`
	ObjectID    uint   `gorm:"uniqueIndex:idx_content_index_object;not null"`
	Title       string
	BodyText    string `gorm:"type:text"`
	URL         string
	// TypeLabel names the type for a reader ("Page", "Snippet: Authors").
	TypeLabel string
	// Page marks a page, the only type whose result says whether it is live.
	Page bool
	// Live is a page's publish state.
	Live      bool
	UpdatedAt time.Time
}

// TableName pins the table name.
func (ContentIndex) TableName() string { return "content_index" }

func (c ContentIndex) result(query string, score float64) SearchResult {
	return SearchResult{
		ContentType: c.ContentType,
		ID:          c.ObjectID,
		Title:       c.Title,
		Snippet:     excerpt(c.BodyText, query, 160),
		Score:       score,
		URL:         c.URL,
		TypeLabel:   c.TypeLabel,
		Page:        c.Page,
		Live:        c.Live,
	}
}

// SimpleBackend is a LIKE-based search backend for SQLite and PostgreSQL.
type SimpleBackend struct {
	db *gorm.DB
}

// NewSimpleBackend builds the simple search backend over db.
func NewSimpleBackend(db *gorm.DB) *SimpleBackend {
	return &SimpleBackend{db: db}
}

func (b *SimpleBackend) conn(ctx context.Context) *gorm.DB {
	return txctx.From(ctx, b.db).Session(&gorm.Session{SkipDefaultTransaction: true})
}

func (b *SimpleBackend) Index(ctx context.Context, entries ...Entry) error {
	if len(entries) == 0 {
		return nil
	}
	rows := make([]ContentIndex, len(entries))
	for i, e := range entries {
		rows[i] = ContentIndex{
			ContentType: e.Type, ObjectID: e.ID, Title: e.Title, BodyText: e.Body, URL: e.URL,
			TypeLabel: e.TypeLabel, Page: e.Page, Live: e.Live, UpdatedAt: time.Now().UTC(),
		}
	}
	err := b.conn(ctx).
		Clauses(clause.OnConflict{
			Columns: []clause.Column{{Name: "content_type"}, {Name: "object_id"}},
			DoUpdates: clause.AssignmentColumns([]string{
				"title", "body_text", "url", "type_label", "page", "live", "updated_at",
			}),
		}).
		CreateInBatches(&rows, 200).Error
	if err != nil {
		return fmt.Errorf("search: indexing %s/%d: %w", entries[0].Type, entries[0].ID, err)
	}
	return nil
}

func (b *SimpleBackend) Remove(ctx context.Context, contentType string, ids ...uint) error {
	if err := b.conn(ctx).Where("content_type = ? AND object_id IN ?", contentType, ids).Delete(&ContentIndex{}).Error; err != nil {
		return fmt.Errorf("search: removing %s: %w", contentType, err)
	}
	return nil
}

func (b *SimpleBackend) Clear(ctx context.Context) error {
	if err := b.conn(ctx).Where("1 = 1").Delete(&ContentIndex{}).Error; err != nil {
		return fmt.Errorf("search: clearing the index: %w", err)
	}
	return nil
}

// Search matches any term in the title or body, ignoring case; title hits score higher.
// Fuzzy mode only matches the start of a word.
func (b *SimpleBackend) Search(ctx context.Context, query string, opts SearchOptions) ([]SearchResult, error) {
	query = strings.TrimSpace(query)
	if query == "" {
		return nil, nil
	}
	queryTerms := terms(query)

	q := b.conn(ctx).Model(&ContentIndex{})
	if len(opts.ContentTypes) > 0 {
		q = q.Where("content_type IN ?", opts.ContentTypes)
	}
	found := b.db
	for _, term := range queryTerms {
		found = found.Or(lookup.Contains(term, "title", "body_text"))
	}
	q = q.Where(found)

	var rows []ContentIndex
	if err := q.Find(&rows).Error; err != nil {
		return nil, fmt.Errorf("search: querying index: %w", err)
	}

	type scored struct {
		row   ContentIndex
		score float64
	}
	var hits []scored
	for _, row := range rows {
		titleL := strings.ToLower(row.Title)
		bodyL := strings.ToLower(row.BodyText)
		s := 0.0
		matched := false
		for _, term := range queryTerms {
			if matchText(titleL, term, opts.Fuzzy) {
				s += 3.0
				matched = true
			}
			if matchText(bodyL, term, opts.Fuzzy) {
				s += 1.0
				matched = true
			}
		}
		if !matched {
			continue
		}
		hits = append(hits, scored{row: row, score: s})
	}

	sort.Slice(hits, func(i, j int) bool {
		if hits[i].score != hits[j].score {
			return hits[i].score > hits[j].score
		}
		return hits[i].row.ID < hits[j].row.ID
	})

	if opts.Offset > 0 {
		if opts.Offset >= len(hits) {
			hits = nil
		} else {
			hits = hits[opts.Offset:]
		}
	}
	if opts.Limit > 0 && len(hits) > opts.Limit {
		hits = hits[:opts.Limit]
	}

	out := make([]SearchResult, 0, len(hits))
	for _, h := range hits {
		out = append(out, h.row.result(query, h.score))
	}
	return out, nil
}

// terms are the words of a query. Nobody types more than 20, and every one costs a search.
func terms(query string) []string {
	words := strings.Fields(strings.ToLower(query))
	return words[:min(len(words), 20)]
}

// matchText reports whether text contains term; in fuzzy mode, at the start of a word.
func matchText(textL, term string, fuzzy bool) bool {
	if !fuzzy {
		return strings.Contains(textL, term)
	}
	for _, w := range strings.Fields(textL) {
		w = strings.Trim(w, ".,;:!?()[]{}\"'")
		if strings.HasPrefix(w, term) {
			return true
		}
	}
	return false
}

// excerpt returns about size letters, not bytes, of body around the first match of query.
func excerpt(body, query string, size int) string {
	lower := strings.ToLower(body)
	at := 0
	for _, t := range append([]string{strings.ToLower(query)}, terms(query)...) {
		if i := strings.Index(lower, t); i >= 0 {
			at = utf8.RuneCountInString(lower[:i])
			break
		}
	}
	letters := []rune(body)
	start := max(at-size/4, 0)
	end := min(start+size, len(letters))
	s := string(letters[start:end])
	if start > 0 {
		s = "…" + s
	}
	if end < len(letters) {
		s += "…"
	}
	return s
}
