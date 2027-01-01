package search

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"gotail.org/internal/lookup"
	"gotail.org/internal/migrate"
	"gotail.org/internal/txctx"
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

// Index leaves out the end of a text with more words than PostgreSQL keeps for one row, such as a catalogue of 100,000 numbers.
func (b *PostgresFTSBackend) Index(ctx context.Context, entries ...Entry) error {
	err := b.index(ctx, entries)
	var refused interface{ SQLState() string }
	if !errors.As(err, &refused) || refused.SQLState() != "54000" {
		return err
	}
	const fits = 400 << 10 // bytes, whatever the words are: with its place, a short one takes twice as much as in the text
	entries = slices.Clone(entries)
	for i, e := range entries {
		if len(e.Body) > fits {
			entries[i].Body = strings.ToValidUTF8(e.Body[:fits], "")
		}
	}
	return b.index(ctx, entries)
}

// index is for a transaction of the project, too: PostgreSQL ends all of it for a row that it refuses, unless that has a part of its own.
func (b *PostgresFTSBackend) index(ctx context.Context, entries []Entry) error {
	if !txctx.Has(ctx) {
		return b.SimpleBackend.Index(ctx, entries...)
	}
	return b.conn(ctx).Transaction(func(tx *gorm.DB) error { return b.SimpleBackend.Index(txctx.With(ctx, tx), entries...) })
}

// matches has the condition and the rank of an entry with every word. A title that is what somebody has typed, or begins with it, comes first,
// and a word in another title counts for more than one in a text.
func (b *PostgresFTSBackend) matches(words []string, isFuzzy bool) (isFound, rank clause.Expression) {
	var quoted []string
	for _, word := range words {
		word = "'" + strings.NewReplacer(`'`, `''`, `\`, `\\`, "<", " ", ">", " ").Replace(word) + "'" // no syntax in quotes
		if isFuzzy {
			word += ":*"
		}
		quoted = append(quoted, word)
	}
	query := gorm.Expr("to_tsquery(?, ?)", b.language, strings.Join(quoted, " & "))
	begins, goesOn, all := lookup.Phrase(words)
	// ts_rank is below 1.
	return gorm.Expr(b.column+" @@ ?", query),
		gorm.Expr("ts_rank("+b.column+", ?) + CASE WHEN title !~ ? THEN 0 WHEN title ~ ? THEN 3 WHEN title ~ ? THEN 2 ELSE 1 END", query, begins, all, goesOn)
}

func (b *PostgresFTSBackend) finds(words []string) (isFound, rank clause.Expression) {
	return b.matches(words, false)
}

// Search finds the objects with every word of query, best first.
func (b *PostgresFTSBackend) Search(ctx context.Context, query string, opts SearchOptions) ([]SearchResult, error) {
	words := lookup.Words(query)
	if len(words) == 0 {
		return nil, nil
	}
	isFound, rank := b.matches(words, opts.Fuzzy)
	q := b.allowed(ctx, opts).Select("*, ? AS score", rank).Where(isFound)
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
