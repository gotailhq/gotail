package search

import (
	"context"
	"fmt"
	"sort"
	"strings"
	"time"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// ContentIndex is the flat, searchable content table maintained by the
// backends. Portable SQL only (LIKE-based), so it runs on SQLite and Postgres.
//
// It carries the words and, beside them, the little the admin needs to render a
// result: what type the object is, and whether a page is live. Those are context
// rather than text, which is why they are their own columns instead of part of
// the body.
type ContentIndex struct {
	ID uint `gorm:"primarykey"`
	// The pair is unique: one object, one row. The indexer upserts on it, so a
	// second save replaces the row instead of adding one, and search relies on
	// it to scan an object once.
	ContentType string `gorm:"size:100;uniqueIndex:idx_content_index_object;not null"`
	ObjectID    uint   `gorm:"uniqueIndex:idx_content_index_object;not null"`
	Title       string `gorm:"size:500"`
	BodyText    string `gorm:"type:text"`
	URL         string `gorm:"size:500"`
	// TypeLabel names the type for a reader ("Page", "Snippet: Authors").
	TypeLabel string `gorm:"size:120"`
	// Page marks a page, the only type whose result says whether it is live.
	Page bool
	// Live is a page's publish state, refreshed on every save.
	Live      bool
	UpdatedAt time.Time
}

// TableName pins the table name.
func (ContentIndex) TableName() string { return "content_index" }

// PortableBackend is a LIKE-based search backend that works on any dialector.
type PortableBackend struct {
	db *gorm.DB
}

// NewPortableBackend builds the portable search backend over db.
func NewPortableBackend(db *gorm.DB) *PortableBackend {
	return &PortableBackend{db: db}
}

// Index upserts the searchable representation of an object. data may contain
// "title", "body_text" (plain text), "url", "type_label", "page" and "live".
//
// The upsert is on (content_type, object_id), so indexing an object again
// replaces its row rather than adding a second one — which is what makes it
// safe to call from a save, twice, or from a rebuild that runs over content
// already indexed.
func (b *PortableBackend) Index(ctx context.Context, contentType string, id uint, data map[string]interface{}) error {
	row := ContentIndex{
		ContentType: contentType,
		ObjectID:    id,
		Title:       strOf(data["title"]),
		BodyText:    strOf(data["body_text"]),
		URL:         strOf(data["url"]),
		TypeLabel:   strOf(data["type_label"]),
		Page:        boolOf(data["page"]),
		Live:        boolOf(data["live"]),
		UpdatedAt:   time.Now().UTC(),
	}
	err := b.db.WithContext(ctx).
		Clauses(clause.OnConflict{
			Columns: []clause.Column{{Name: "content_type"}, {Name: "object_id"}},
			DoUpdates: clause.AssignmentColumns([]string{
				"title", "body_text", "url", "type_label", "page", "live", "updated_at",
			}),
		}).
		Create(&row).Error
	if err != nil {
		return fmt.Errorf("search: indexing %s/%d: %w", contentType, id, err)
	}
	return nil
}

// Remove drops the index row for (contentType, id).
func (b *PortableBackend) Remove(ctx context.Context, contentType string, id uint) error {
	if err := b.db.WithContext(ctx).
		Where("content_type = ? AND object_id = ?", contentType, id).
		Delete(&ContentIndex{}).Error; err != nil {
		return fmt.Errorf("search: removing %s/%d: %w", contentType, id, err)
	}
	return nil
}

// Search runs a case-insensitive LIKE search over title and body. The match runs
// in SQL, so a query reads back the rows that matched rather than the whole
// index; the ranking then runs over those. Title hits score higher than body
// hits. Fuzzy mode widens each term with a wildcard.
func (b *PortableBackend) Search(ctx context.Context, query string, opts SearchOptions) ([]SearchResult, error) {
	query = strings.TrimSpace(query)
	if query == "" {
		return nil, nil
	}
	queryTerms := terms(query, opts.Fuzzy)

	q := b.db.WithContext(ctx).Model(&ContentIndex{})
	if len(opts.ContentTypes) > 0 {
		q = q.Where("content_type IN ?", opts.ContentTypes)
	}
	// A row matches when any term appears in its title or its body. Searching the
	// two columns as one string costs one pass per term instead of two, and a
	// term never holds a space, so the test is exactly the two-column one.
	//
	// The match only moves into SQL for terms SQL folds the way Go does: LOWER in
	// SQLite folds ASCII and nothing else, so a term holding another letter
	// ("über") could match here and miss there. Those rows are read and matched
	// below instead — slower, and always right.
	if asciiTerms(queryTerms) {
		conds := make([]string, 0, len(queryTerms))
		args := make([]any, 0, len(queryTerms))
		for _, term := range queryTerms {
			conds = append(conds, `LOWER(coalesce(title, '') || ' ' || coalesce(body_text, '')) LIKE ? ESCAPE '\'`)
			args = append(args, "%"+likeEscape(term)+"%")
		}
		q = q.Where(strings.Join(conds, " OR "), args...)
	}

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
		out = append(out, SearchResult{
			ContentType: h.row.ContentType,
			ID:          h.row.ObjectID,
			Title:       h.row.Title,
			Snippet:     excerpt(h.row.BodyText, query, 160),
			Score:       h.score,
			URL:         h.row.URL,
			TypeLabel:   h.row.TypeLabel,
			Page:        h.row.Page,
			Live:        h.row.Live,
		})
	}
	return out, nil
}

// RebuildIndex is a no-op for the portable backend (the index table is the
// source of truth); it verifies the table exists.
func (b *PortableBackend) RebuildIndex(ctx context.Context) error {
	if err := b.db.WithContext(ctx).AutoMigrate(&ContentIndex{}); err != nil {
		return fmt.Errorf("search: rebuilding index: %w", err)
	}
	return nil
}

// terms splits a query into lowercase search terms.
func terms(query string, _ bool) []string {
	var out []string
	for _, t := range strings.Fields(strings.ToLower(query)) {
		out = append(out, t)
	}
	return out
}

// matchText reports whether text contains term; in fuzzy mode a word starting
// with the term counts as a match (prefix semantics).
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

// likeEscape escapes the wildcards of a LIKE pattern, so a search for "50%" asks
// for the text and not for everything.
func likeEscape(s string) string {
	s = strings.ReplaceAll(s, `\`, `\\`)
	s = strings.ReplaceAll(s, `%`, `\%`)
	return strings.ReplaceAll(s, `_`, `\_`)
}

// asciiTerms reports whether every term is ASCII, which is when SQL's LOWER and
// Go's agree on what the lowercase of a string is.
func asciiTerms(terms []string) bool {
	for _, term := range terms {
		for i := 0; i < len(term); i++ {
			if term[i] >= 0x80 {
				return false
			}
		}
	}
	return true
}

// excerpt returns a short window of body text around the first query match.
func excerpt(body, query string, max int) string {
	bodyL := strings.ToLower(body)
	qL := strings.ToLower(strings.TrimSpace(query))
	pos := strings.Index(bodyL, qL)
	if pos < 0 {
		for _, t := range terms(query, false) {
			if p := strings.Index(bodyL, t); p >= 0 {
				pos = p
				break
			}
		}
	}
	if pos < 0 {
		if len(body) > max {
			return body[:max] + "…"
		}
		return body
	}
	start := pos - max/4
	if start < 0 {
		start = 0
	}
	end := pos + max*3/4
	if end > len(body) {
		end = len(body)
	}
	s := body[start:end]
	if start > 0 {
		s = "…" + s
	}
	return s
}

func strOf(v interface{}) string {
	s, _ := v.(string)
	return s
}

func boolOf(v interface{}) bool {
	b, _ := v.(bool)
	return b
}
