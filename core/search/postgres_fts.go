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

// Search runs a tsquery search ranked by ts_rank with ts_headline snippets.
// Fuzzy mode turns each term into a prefix query (word:*).
func (b *PostgresFTSBackend) Search(ctx context.Context, query string, opts SearchOptions) ([]SearchResult, error) {
	query = strings.TrimSpace(query)
	if query == "" {
		return nil, nil
	}

	tsq := make([]string, 0)
	for _, t := range terms(query, opts.Fuzzy) {
		t = strings.ReplaceAll(t, "'", "")
		if opts.Fuzzy {
			tsq = append(tsq, t + ":*")
		} else {
			tsq = append(tsq, t)
		}
	}
	tsquery := strings.Join(tsq, " & ")

	q := b.db.WithContext(ctx).Raw(
		`SELECT f.content_type, f.object_id, f.title, f.body_text, f.url,
		        coalesce(i.type_label, '') AS type_label,
		        coalesce(i.page, false)   AS page,
		        coalesce(i.live, false)   AS live,
		        ts_rank(f.tsv, to_tsquery($1)) AS score
		 FROM search_fts f
		 LEFT JOIN content_index i
		        ON i.content_type = f.content_type AND i.object_id = f.object_id
		 WHERE f.tsv @@ to_tsquery($1)`, tsquery)
	if len(opts.ContentTypes) > 0 {
		q = q.Where("f.content_type IN ?", opts.ContentTypes)
	}
	if opts.Limit > 0 {
		q = q.Limit(opts.Limit)
	}
	if opts.Offset > 0 {
		q = q.Offset(opts.Offset)
	}

	var rows []ftsRow
	if err := q.Order("score DESC").Find(&rows).Error; err != nil {
		return nil, fmt.Errorf("search: FTS query: %w", err)
	}

	out := make([]SearchResult, 0, len(rows))
	for _, r := range rows {
		snippet, err := b.headline(ctx, r.BodyText, tsquery)
		if err != nil {
			snippet = excerpt(r.BodyText, query, 160)
		}
		out = append(out, SearchResult{
			ContentType: r.ContentType,
			ID:          r.ObjectID,
			Title:       r.Title,
			Snippet:     snippet,
			Score:       r.Score,
			URL:         r.URL,
			TypeLabel:   r.TypeLabel,
			Page:        r.Page,
			Live:        r.Live,
		})
	}
	return out, nil
}

// headline asks Postgres for a highlighted excerpt around the matches.
func (b *PostgresFTSBackend) headline(ctx context.Context, body, tsquery string) (string, error) {
	var s string
	err := b.db.WithContext(ctx).Raw(
		`SELECT ts_headline('english', $1, to_tsquery($2))`, body, tsquery).Scan(&s).Error
	if err != nil {
		return "", err
	}
	return s, nil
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
}
