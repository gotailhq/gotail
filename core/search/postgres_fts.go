package search

import (
	"context"
	"fmt"
	"regexp"
	"strings"

	"gorm.io/gorm"

	"gotail.org/internal/migrate"

	"gotail.org/internal/lookup"
)

// PostgresFTSBackend is SimpleBackend with PostgreSQL's full-text search, which stays fast
// on a large site. It finds whole words, and in fuzzy mode the start of a word.
type PostgresFTSBackend struct {
	SimpleBackend
	language, column string
}

// NewPostgresFTSBackend prepares full-text search for a language that PostgreSQL knows:
// "english" also finds "running" for "run". "simple" suits every language, but only finds
// words as they are written.
func NewPostgresFTSBackend(db *gorm.DB, language string) (*PostgresFTSBackend, error) {
	if !regexp.MustCompile(`^[a-z_]+$`).MatchString(language) {
		return nil, fmt.Errorf("search: %q is not a text search configuration", language)
	}
	b := &PostgresFTSBackend{SimpleBackend{db: db}, language, "words_" + language}
	if err := migrate.OneAtATime(db, func() error { return db.Transaction(b.prepare) }); err != nil {
		return nil, fmt.Errorf("search: preparing full-text search: %w", err)
	}
	return b, nil
}

func (b *PostgresFTSBackend) prepare(tx *gorm.DB) error {
	if err := tx.AutoMigrate(&ContentIndex{}); err != nil {
		return err
	}
	var columns []string
	if err := tx.Raw(`SELECT column_name FROM information_schema.columns
		WHERE table_schema = current_schema() AND table_name = 'gotail_content_index' AND column_name LIKE 'words\_%'`).Scan(&columns).Error; err != nil {
		return err
	}
	for _, column := range columns {
		if column == b.column {
			return nil
		}
		if err := tx.Exec("ALTER TABLE gotail_content_index DROP COLUMN " + column).Error; err != nil {
			return err
		}
	}
	// The texts are plain, but PostgreSQL would take "<b and c>" for a tag and leave it out.
	if err := tx.Exec(fmt.Sprintf(`ALTER TABLE gotail_content_index ADD COLUMN %s tsvector GENERATED ALWAYS AS (
		setweight(to_tsvector('%[2]s', translate(coalesce(title, ''), '<>', '  ')), 'A') ||
		setweight(to_tsvector('%[2]s', translate(coalesce(body_text, ''), '<>', '  ')), 'B')) STORED`,
		b.column, b.language)).Error; err != nil {
		return err
	}
	return tx.Exec("CREATE INDEX ON gotail_content_index USING gin (" + b.column + ")").Error
}

// Search finds the objects with every word of query, best first. A word in a title counts
// for more.
func (b *PostgresFTSBackend) Search(ctx context.Context, query string, opts SearchOptions) ([]SearchResult, error) {
	var words []string
	for _, term := range lookup.Words(query) {
		word := "'" + strings.NewReplacer(`'`, `''`, `\`, `\\`, "<", " ", ">", " ").Replace(term) + "'" // no syntax in quotes
		if opts.Fuzzy {
			word += ":*"
		}
		words = append(words, word)
	}
	if len(words) == 0 {
		return nil, nil
	}
	tsquery := gorm.Expr("to_tsquery(?, ?)", b.language, strings.Join(words, " & "))
	q := b.conn(ctx).Model(&ContentIndex{}).Select("*, ts_rank("+b.column+", ?) AS score", tsquery).
		Where(b.column+" @@ ?", tsquery)
	if len(opts.ContentTypes) > 0 {
		q = q.Where("content_type IN ?", opts.ContentTypes)
	}
	if opts.Live {
		q = q.Where("live = ?", true)
	}
	if opts.Limit > 0 {
		q = q.Limit(opts.Limit)
	}
	var rows []struct {
		ContentIndex
		Score float64
	}
	if err := q.Order("score DESC, id").Offset(opts.Offset).Find(&rows).Error; err != nil {
		return nil, fmt.Errorf("search: full-text query: %w", err)
	}
	out := make([]SearchResult, len(rows))
	for i, row := range rows {
		out[i] = row.result(query, row.Score)
	}
	return out, nil
}
