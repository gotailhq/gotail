package search

import (
	"context"
	"fmt"
	"sort"
	"strings"
	"time"

	"gorm.io/gorm"
)

// ContentIndex is the flat, searchable content table maintained by the
// backends. Portable SQL only (LIKE-based), so it runs on SQLite and Postgres.
type ContentIndex struct {
	ID          uint      `gorm:"primarykey"`
	ContentType string    `gorm:"size:100;index;not null"`
	ObjectID    uint      `gorm:"index;not null"`
	Title       string    `gorm:"size:500"`
	BodyText    string    `gorm:"type:text"`
	URL         string    `gorm:"size:500"`
	UpdatedAt   time.Time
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
// "title", "body_text" (plain text), and "url".
func (b *PortableBackend) Index(ctx context.Context, contentType string, id uint, data map[string]interface{}) error {
	row := ContentIndex{
		ContentType: contentType,
		ObjectID:    id,
		Title:       strOf(data["title"]),
		BodyText:    strOf(data["body_text"]),
		URL:         strOf(data["url"]),
		UpdatedAt:   time.Now().UTC(),
	}
	res := b.db.WithContext(ctx).
		Where("content_type = ? AND object_id = ?", contentType, id).
		Assign(row).
		FirstOrCreate(&row)
	if res.Error != nil {
		return fmt.Errorf("search: indexing %s/%d: %w", contentType, id, res.Error)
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

// Search runs a case-insensitive LIKE search over title and body. Title hits
// score higher than body hits. Fuzzy mode widens each term with a wildcard.
func (b *PortableBackend) Search(ctx context.Context, query string, opts SearchOptions) ([]SearchResult, error) {
	query = strings.TrimSpace(query)
	if query == "" {
		return nil, nil
	}

	var rows []ContentIndex
	q := b.db.WithContext(ctx).Model(&ContentIndex{})
	if len(opts.ContentTypes) > 0 {
		q = q.Where("content_type IN ?", opts.ContentTypes)
	}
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
		for _, term := range terms(query, opts.Fuzzy) {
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
