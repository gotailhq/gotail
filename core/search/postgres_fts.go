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

// Search finds the objects with every word of query, best first. A title that is what somebody has typed, or begins with it,
// comes first, and a word in another title counts for more than one in a text.
func (b *PostgresFTSBackend) Search(ctx context.Context, query string, opts SearchOptions) ([]SearchResult, error) {
	var words []string
	terms := lookup.Words(query)
	for _, term := range terms {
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
	begins, goesOn, all := lookup.Phrase(terms)
	// The rank is below 1.
	q := b.allowed(ctx, opts).Select("*, ts_rank("+b.column+", ?) + CASE WHEN title !~ ? THEN 0 WHEN title ~ ? THEN 3 WHEN title ~ ? THEN 2 ELSE 1 END AS score",
		tsquery, begins, all, goesOn).Where(b.column+" @@ ?", tsquery)
	if opts.Limit > 0 {
		q = q.Limit(opts.Limit)
	}
	type hit struct {
		ContentIndex
		Score float64
	}
	out := []SearchResult{}
	err := each(q.Order("score DESC, id").Offset(opts.Offset), func(h hit) { out = append(out, h.result(query, h.Score)) })
	if err != nil {
		return nil, fmt.Errorf("search: full-text query: %w", err)
	}
	return out, nil
}
