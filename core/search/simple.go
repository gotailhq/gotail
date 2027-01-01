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
	ContentType string `gorm:"uniqueIndex:idx_gotail_content_index_object;index:idx_gotail_content_index_state;not null"`
	ObjectID    uint   `gorm:"uniqueIndex:idx_gotail_content_index_object;index:idx_gotail_content_index_state;not null"`
	Title       string
	BodyText    string `gorm:"type:text"`
	URL         string
	// TypeLabel names the type for a reader ("Page", "Snippet: Authors").
	TypeLabel string
	// Page marks a page, the only type whose result says whether it is live.
	Page bool `gorm:"index:idx_gotail_content_index_state"`
	// Live is a page's publish state.
	Live      bool `gorm:"index:idx_gotail_content_index_state"`
	UpdatedAt time.Time
	// State is another number after every change of the object, by which Refresh knows an old entry. With the index SQLite
	// does not read through all texts for that.
	State int64 `gorm:"index:idx_gotail_content_index_state"`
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
	if opts.hidesTrash {
		q = q.Where("NOT (page AND object_id IN (?))", b.db.Unscoped().Model(&page.BasePage{}).Select("id").Where("deleted_at IS NOT NULL"))
	}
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
			TypeLabel: e.TypeLabel, Page: e.Page, Live: e.Live, UpdatedAt: time.Now().UTC(), State: e.state,
		}
	}
	err := b.conn(ctx).
		Clauses(clause.OnConflict{
			Columns: []clause.Column{{Name: "content_type"}, {Name: "object_id"}},
			DoUpdates: clause.AssignmentColumns([]string{
				"title", "body_text", "url", "type_label", "page", "live", "updated_at", "state",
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

// Search matches any term in the title or body, ignoring case. A title that is what somebody has typed, or begins with it,
// comes first, and a hit in another title before one in a text. Fuzzy mode only matches the start of a word.
func (b *SimpleBackend) Search(ctx context.Context, query string, opts SearchOptions) ([]SearchResult, error) {
	queryTerms := lookup.Words(query)
	if len(queryTerms) == 0 {
		return nil, nil
	}

	found := b.db
	for _, term := range queryTerms {
		found = found.Or(lookup.Contains(term, "title", "body_text"))
	}
	type hit struct {
		id    uint
		score float64
	}
	var hits []hit
	var ids []uint
	typed, all := strings.Join(queryTerms, " "), float64(len(queryTerms))
	err := b.allowed(ctx, opts).Order("id").Pluck("id", &ids).Error
	rate := func(row ContentIndex) {
		title, titleL, bodyL := lookup.Words(row.Title), strings.ToLower(row.Title), strings.ToLower(row.BodyText)
		score := 0.0
		for _, term := range queryTerms {
			if matchText(titleL, term, opts.Fuzzy) {
				score += 3
			}
			if slices.Contains(title, term) {
				score += 2
			}
			if matchText(bodyL, term, opts.Fuzzy) {
				score++
			}
		}
		if score == 0 {
			return
		}
		if name := strings.Join(title, " "); name == typed {
			score += 4 * all
		} else if strings.HasPrefix(name, typed) {
			score += 2 * all
		}
		hits = append(hits, hit{row.ID, score})
	}
	// In portions, because nobody can save on SQLite while one of them is being read.
	for some := range slices.Chunk(ids, 500) {
		if err == nil {
			err = each(b.allowed(ctx, opts).Where(found).Where("id BETWEEN ? AND ?", some[0], some[len(some)-1]).Select("id", "title", "body_text"), rate)
		}
	}
	if err != nil {
		return nil, fmt.Errorf("search: querying index: %w", err)
	}
	slices.SortFunc(hits, func(a, b hit) int {
		return cmp.Or(cmp.Compare(b.score, a.score), cmp.Compare(a.id, b.id))
	})
	hits = hits[min(max(opts.Offset, 0), len(hits)):]
	if opts.Limit > 0 {
		hits = hits[:min(opts.Limit, len(hits))]
	}

	shown := make(map[uint]SearchResult, len(hits))
	for some := range slices.Chunk(hits, 1000) { // a statement holds a limited number of values
		ids := make([]uint, len(some))
		for i, h := range some {
			ids[i] = h.id
		}
		err := each(b.conn(ctx).Model(&ContentIndex{}).Where("id IN ?", ids), func(row ContentIndex) { shown[row.ID] = row.result(query, 0) })
		if err != nil {
			return nil, fmt.Errorf("search: reading the results: %w", err)
		}
	}
	out := make([]SearchResult, 0, len(hits))
	for _, h := range hits {
		if result, ok := shown[h.id]; ok { // or somebody has removed it since
			result.Score = h.score
			out = append(out, result)
		}
	}
	return out, nil
}

// each passes on one row after the other: the texts of all that match may be more than a small server has memory for.
func each[T any](q *gorm.DB, do func(row T)) error {
	rows, err := q.Rows()
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var row T
		if err := q.ScanRows(rows, &row); err != nil {
			return err
		}
		do(row)
	}
	return rows.Err()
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

// excerpt returns about size letters, not bytes, of body around the first match of query. It cuts between two words.
func excerpt(body, query string, size int) string {
	lower := strings.ToLower(body)
	at, length := 0, 0
	for _, t := range append([]string{strings.ToLower(strings.TrimSpace(query))}, lookup.Words(query)...) {
		if i := strings.Index(lower, t); i >= 0 {
			at, length = utf8.RuneCountInString(lower[:i]), utf8.RuneCountInString(t)
			break
		}
	}
	letters := []rune(body)
	start := max(at-size/4, 0)
	end := min(start+size, len(letters))
	if start > 0 && !unicode.IsSpace(letters[start-1]) {
		start += 1 + slices.IndexFunc(letters[start:min(at, end)], unicode.IsSpace) // or 0, in a language without spaces
	}
	if end < len(letters) {
		for i := end; i > at+length; i-- {
			if unicode.IsSpace(letters[i]) {
				end = i
				break
			}
		}
	}
	s := string(letters[start:end])
	if start > 0 {
		s = "…" + s
	}
	if end < len(letters) {
		s += "…"
	}
	return s
}
