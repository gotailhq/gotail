package search

import (
	"cmp"
	"context"
	"fmt"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"gotail.org/core/page"
	"gotail.org/internal/lookup"
	"gotail.org/internal/txctx"
)

// ContentIndex is the table of searchable text, with one row per object.
type ContentIndex struct {
	ID          uint   `gorm:"primarykey"`
	ContentType string `gorm:"uniqueIndex:idx_gotail_content_index_object;not null"`
	ObjectID    uint   `gorm:"uniqueIndex:idx_gotail_content_index_object;not null"`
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
func (ContentIndex) TableName() string { return "gotail_content_index" }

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

// allowed is every object that opts does not leave out.
func (b *SimpleBackend) allowed(ctx context.Context, opts SearchOptions) *gorm.DB {
	q := b.conn(ctx).Model(&ContentIndex{})
	if len(opts.ContentTypes) > 0 {
		q = q.Where("content_type IN ?", opts.ContentTypes)
	}
	if opts.Live {
		q = q.Where("live = ?", true)
	}
	if opts.Site.ID != 0 {
		q = q.Where("page = ? OR object_id IN (?)", false, opts.Site.Pages(b.db.Model(&page.BasePage{}).Select("id")))
	}
	return q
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
	queryTerms := lookup.Words(query)
	if len(queryTerms) == 0 {
		return nil, nil
	}

	found := b.db
	for _, term := range queryTerms {
		found = found.Or(lookup.Contains(term, "title", "body_text"))
	}
	var rows []ContentIndex
	if err := b.allowed(ctx, opts).Where(found).Find(&rows).Error; err != nil {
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
		score := 0.0
		for _, term := range queryTerms {
			if matchText(titleL, term, opts.Fuzzy) {
				score += 3
			}
			if matchText(bodyL, term, opts.Fuzzy) {
				score++
			}
		}
		if score > 0 {
			hits = append(hits, scored{row, score})
		}
	}
	slices.SortFunc(hits, func(a, b scored) int {
		return cmp.Or(cmp.Compare(b.score, a.score), cmp.Compare(a.row.ID, b.row.ID))
	})
	hits = hits[min(max(opts.Offset, 0), len(hits)):]
	if opts.Limit > 0 {
		hits = hits[:min(opts.Limit, len(hits))]
	}

	out := make([]SearchResult, 0, len(hits))
	for _, h := range hits {
		out = append(out, h.row.result(query, h.score))
	}
	return out, nil
}

// matchText reports whether text contains term; in fuzzy mode, at the start of a word, also of one in quotes or
// behind a hyphen.
func matchText(textL, term string, fuzzy bool) bool {
	for at := 0; ; at++ {
		next := strings.Index(textL[at:], term)
		if next < 0 {
			return false
		}
		at += next
		before, _ := utf8.DecodeLastRuneInString(textL[:at])
		if !fuzzy || !unicode.IsLetter(before) && !unicode.IsNumber(before) {
			return true
		}
	}
}

// excerpt returns about size letters, not bytes, of body around the first match of query.
func excerpt(body, query string, size int) string {
	lower := strings.ToLower(body)
	at := 0
	for _, t := range append([]string{strings.ToLower(strings.TrimSpace(query))}, lookup.Words(query)...) {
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
