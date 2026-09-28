package search

import (
	"context"
	"fmt"
	"strings"

	"gorm.io/gorm"
)

// PostgresFTSBackend is the production full-text backend using Postgres
// tsvector/tsquery. It is isolated here so core packages stay portable; it
// only works against a Postgres dialector at runtime.
type PostgresFTSBackend struct {
	db *gorm.DB
}

// NewPostgresFTSBackend builds the Postgres FTS backend over db and ensures
// its schema exists.
func NewPostgresFTSBackend(db *gorm.DB) (*PostgresFTSBackend, error) {
	b := &PostgresFTSBackend{db: db}
	if err := b.ensureSchema(context.Background()); err != nil {
		return nil, err
	}
	return b, nil
}

// ensureSchema creates the FTS table with a stored tsvector and GIN index.
func (b *PostgresFTSBackend) ensureSchema(ctx context.Context) error {
	stmts := []string{
		`CREATE TABLE IF NOT EXISTS search_fts (
			content_type text NOT NULL,
			object_id    bigint NOT NULL,
			title        text NOT NULL DEFAULT '',
			body_text    text NOT NULL DEFAULT '',
			url          text NOT NULL DEFAULT '',
			tsv tsvector GENERATED ALWAYS AS (to_tsvector('english', coalesce(title, '') || ' ' || coalesce(body_text, ''))) STORED,
			PRIMARY KEY (content_type, object_id)
		)`,
		`CREATE INDEX IF NOT EXISTS idx_search_fts_tsv ON search_fts USING gin (tsv)`,
	}
	for _, s := range stmts {
		if err := b.db.WithContext(ctx).Exec(s).Error; err != nil {
			return fmt.Errorf("search: FTS schema: %w", err)
		}
	}
	return nil
}

// Index upserts a row into the FTS table.
func (b *PostgresFTSBackend) Index(ctx context.Context, contentType string, id uint, data map[string]interface{}) error {
	res := b.db.WithContext(ctx).Exec(
		`INSERT INTO search_fts (content_type, object_id, title, body_text, url)
		 VALUES (?, ?, ?, ?, ?)
		 ON CONFLICT (content_type, object_id) DO UPDATE SET
			title = excluded.title, body_text = excluded.body_text, url = excluded.url`,
		contentType, id, strOf(data["title"]), strOf(data["body_text"]), strOf(data["url"]))
	if res.Error != nil {
		return fmt.Errorf("search: FTS indexing %s/%d: %w", contentType, id, res.Error)
	}
	return nil
}

// Remove deletes the row for (contentType, id).
func (b *PostgresFTSBackend) Remove(ctx context.Context, contentType string, id uint) error {
	res := b.db.WithContext(ctx).Exec(
		`DELETE FROM search_fts WHERE content_type = ? AND object_id = ?`, contentType, id)
	if res.Error != nil {
		return fmt.Errorf("search: FTS removing %s/%d: %w", contentType, id, res.Error)
	}
	return nil
}

// Search runs a tsquery search ranked by ts_rank, with the highlighted excerpt
// computed in the same statement. Fuzzy mode turns each term into a prefix query
// (word:*).
func (b *PostgresFTSBackend) Search(ctx context.Context, query string, opts SearchOptions) ([]SearchResult, error) {
	query = strings.TrimSpace(query)
	if query == "" {
		return nil, nil
	}
	tsquery := tsqueryFrom(query, opts.Fuzzy)
	if tsquery == "" {
		return nil, nil
	}

	sql := `SELECT f.content_type, f.object_id, f.title, f.body_text, f.url,
	               coalesce(i.type_label, '') AS type_label,
	               coalesce(i.page, false)    AS page,
	               coalesce(i.live, false)    AS live,
	               ts_rank(f.tsv, to_tsquery(?)) AS score,
	               ts_headline('english', f.body_text, to_tsquery(?)) AS snippet
	         FROM search_fts f
	         LEFT JOIN content_index i
	                ON i.content_type = f.content_type AND i.object_id = f.object_id
	         WHERE f.tsv @@ to_tsquery(?)`
	args := []any{tsquery, tsquery, tsquery}
	if len(opts.ContentTypes) > 0 {
		sql += " AND f.content_type IN ?"
		args = append(args, opts.ContentTypes)
	}
	sql += " ORDER BY score DESC"
	if opts.Limit > 0 {
		sql += " LIMIT ?"
		args = append(args, opts.Limit)
	}
	if opts.Offset > 0 {
		sql += " OFFSET ?"
		args = append(args, opts.Offset)
	}

	var rows []ftsRow
	if err := b.db.WithContext(ctx).Raw(sql, args...).Scan(&rows).Error; err != nil {
		return nil, fmt.Errorf("search: FTS query: %w", err)
	}

	out := make([]SearchResult, 0, len(rows))
	for _, r := range rows {
		out = append(out, SearchResult{
			ContentType: r.ContentType,
			ID:          r.ObjectID,
			Title:       r.Title,
			Snippet:     r.Snippet,
			Score:       r.Score,
			URL:         r.URL,
			TypeLabel:   r.TypeLabel,
			Page:        r.Page,
			Live:        r.Live,
		})
	}
	return out, nil
}

// tsqueryFrom turns a search box's text into a tsquery: every term is reduced to
// letters and digits, so punctuation cannot be read as query syntax, and the
// terms are ANDed. An empty answer matches nothing.
func tsqueryFrom(query string, fuzzy bool) string {
	parts := make([]string, 0, 4)
	for _, term := range terms(query, fuzzy) {
		term = strings.Map(func(r rune) rune {
			switch {
			case r >= 'a' && r <= 'z', r >= '0' && r <= '9':
				return r
			}
			return -1
		}, term)
		if term == "" {
			continue
		}
		if fuzzy {
			term += ":*"
		}
		parts = append(parts, term)
	}
	return strings.Join(parts, " & ")
}

// RebuildIndex recreates the FTS table from the portable content index.
func (b *PostgresFTSBackend) RebuildIndex(ctx context.Context) error {
	res := b.db.WithContext(ctx).Exec(
		`INSERT INTO search_fts (content_type, object_id, title, body_text, url)
		 SELECT content_type, object_id, title, body_text, url FROM content_index
		 ON CONFLICT (content_type, object_id) DO UPDATE SET
			title = excluded.title, body_text = excluded.body_text, url = excluded.url`)
	if res.Error != nil {
		return fmt.Errorf("search: FTS rebuild: %w", res.Error)
	}
	return nil
}

type ftsRow struct {
	ContentType string  `gorm:"column:content_type"`
	ObjectID    uint    `gorm:"column:object_id"`
	Title       string  `gorm:"column:title"`
	BodyText    string  `gorm:"column:body_text"`
	URL         string  `gorm:"column:url"`
	TypeLabel   string  `gorm:"column:type_label"`
	Page        bool    `gorm:"column:page"`
	Live        bool    `gorm:"column:live"`
	Score       float64 `gorm:"column:score"`
	Snippet     string  `gorm:"column:snippet"`
}
