package search

import (
	"context"
	"fmt"
	"reflect"
	"regexp"
	"strings"
	"sync"
	"sync/atomic"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"
	"gorm.io/gorm/schema"

	"gotail.org/core/media"
	"gotail.org/core/page"
	"gotail.org/core/snippet"
	"gotail.org/internal/lookup"
)

// For finds what has all of these words, in its title or in its text:
//
//	var stories []models.Story
//	err := db.Scopes(search.For("night ferry")).Where("live").Limit(20).Find(&stories).Error
//
// It works for page types, snippets, images and documents, and page.BasePage stands for the pages of all types. The best match comes
// first, unless the query has an Order. Without any words it finds nothing. A search backend of the project is asked for the best 1,000
// results, and the rest of the query chooses from these.
//
// A program without gotail.New finds what the one with it has put into its index.
func For(words string) func(db *gorm.DB) *gorm.DB {
	return func(db *gorm.DB) *gorm.DB {
		s := &search{words: words, terms: lookup.Words(words), index: IndexerOf(db), ctx: db.Statement.Context}
		if _, inTx := db.Statement.ConnPool.(gorm.TxCommitter); s.index != nil && !inTx && !db.DryRun { // one that writes nothing until it is over
			s.index.noticeOthers(s.ctx)
		}
		db = db.Where(found{s})
		return bestFirst(bracketed(db), ranking{s})
	}
}

// bracketed puts all conditions but the last one into brackets when there is an Or among them, or it would leave out that one.
func bracketed(db *gorm.DB) *gorm.DB {
	c := db.Statement.Clauses["WHERE"]
	where, _ := c.Expression.(clause.Where)
	n := len(where.Exprs) - 1
	if n < 1 {
		return db
	}
	c.Expression = clause.Where{Exprs: []clause.Expression{clause.And(where.Exprs[:n]...), where.Exprs[n]}}
	db.Statement.Clauses["WHERE"] = c
	return db
}

// search is one call of For. What it is about turns out when the SQL is written, because a condition may be a part of another one.
type search struct {
	words string
	terms []string
	index *Indexer
	ctx   context.Context

	mu    sync.Mutex
	asked map[string][]uint // the answers of a backend of the project, by type
}

// finder is a backend whose index is a table beside the content, so that it can take part in a query on that.
type finder interface {
	// finds has the condition for an entry with all of these words, and a number that is higher for a better match.
	finds(words []string) (isFound, rank clause.Expression)
}

// finder is nil with a backend of the project, also when that has one of GoTail's inside, and with an index in another database.
func (s *search) finder() finder {
	if s.index == nil {
		return &SimpleBackend{}
	}
	if !s.index.isBeside {
		return nil
	}
	switch b := s.index.backend.(type) {
	case *SimpleBackend:
		return b
	case *PostgresFTSBackend:
		return b
	}
	return nil
}

// ask is for a backend of the project. Of what it finds, only the IDs count.
func (s *search) ask(types []string) ([]uint, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	key := strings.Join(types, "\n")
	if ids, ok := s.asked[key]; ok {
		return ids, nil
	}
	results, err := s.index.backend.Search(s.ctx, s.words, SearchOptions{ContentTypes: types, Limit: 1000})
	if err != nil {
		return nil, fmt.Errorf("search: %w", err)
	}
	ids := make([]uint, len(results))
	for i, r := range results {
		ids[i] = r.ID
	}
	if s.asked == nil {
		s.asked = map[string][]uint{}
	}
	s.asked[key] = ids
	return ids, nil
}

// entriesOf says which entries of the index belong to a query: the type of the one for a row, which is a column for pages of all types, and
// the condition for all of them.
func entriesOf(s *schema.Schema) (contentType any, which clause.Expression, types []string, err error) {
	if s == nil {
		return nil, nil, nil, fmt.Errorf("search: For needs a model, as in db.Model(&models.Story{})")
	}
	if s.ModelType == reflect.TypeFor[page.BasePage]() {
		return clause.Column{Table: clause.CurrentTable, Name: "content_type"}, clause.Expr{SQL: "page"}, page.AllPageTypes(), nil
	}
	key := ""
	model := reflect.New(s.ModelType).Interface()
	if p, ok := model.(page.PageInterface); ok {
		key = p.ContentType()
	} else if s.Table == media.ImageTable() {
		key = MediaImageKey
	} else if s.Table == media.DocumentTable() {
		key = MediaDocumentKey
	} else if _, ok := model.(snippet.SnippetInterface); ok {
		key = SnippetKey(s.Table)
	} else {
		return nil, nil, nil, fmt.Errorf("search: For finds pages, snippets, images and documents, and %s is none of them", s.ModelType)
	}
	return key, clause.Expr{SQL: "content_type = ?", Vars: []any{key}}, []string{key}, nil
}

// found is the condition.
type found struct{ *search }

func (f found) Build(b clause.Builder) {
	stmt, isStatement := b.(*gorm.Statement)
	if !isStatement || len(f.terms) == 0 {
		_, _ = b.WriteString("1 = 0")
		return
	}
	_, which, types, err := entriesOf(stmt.Schema)
	if err == nil {
		if finder := f.finder(); finder != nil {
			isFound, _ := finder.finds(f.terms)
			clause.Expr{SQL: "? IN (SELECT object_id FROM gotail_content_index WHERE ? AND ?)", Vars: []any{clause.PrimaryColumn, which, isFound}}.Build(b)
			return
		}
		var ids []uint
		if ids, err = f.ask(types); err == nil && len(ids) > 0 {
			clause.IN{Column: clause.PrimaryColumn, Values: anys(ids)}.Build(b)
			return
		}
	}
	_ = stmt.AddError(err)
	_, _ = stmt.WriteString("1 = 0")
}

func anys(ids []uint) (all []any) {
	for _, id := range ids {
		all = append(all, id)
	}
	return all
}

// ranking is the order: the best match first, and then the newest.
type ranking struct{ *search }

func (r ranking) Build(b clause.Builder) {
	stmt, isStatement := b.(*gorm.Statement)
	if isStatement && len(r.terms) > 0 {
		contentType, _, types, err := entriesOf(stmt.Schema)
		if finder := r.finder(); err == nil && finder != nil {
			_, rank := finder.finds(r.terms)
			clause.Expr{
				SQL:  "(SELECT ? FROM gotail_content_index WHERE content_type = ? AND object_id = ?) DESC, ",
				Vars: []any{rank, contentType, clause.PrimaryColumn},
			}.Build(b)
		} else if err == nil {
			if ids, err := r.ask(types); err == nil && len(ids) > 0 {
				place := clause.Expr{SQL: "CASE ?", Vars: []any{clause.PrimaryColumn}}
				for i, id := range ids {
					place.SQL += fmt.Sprintf(" WHEN ? THEN %d", i)
					place.Vars = append(place.Vars, id)
				}
				place.SQL += " END, "
				place.Build(b)
			}
		}
	}
	clause.Expr{SQL: "? DESC", Vars: []any{clause.PrimaryColumn}}.Build(b)
}

// bestFirst orders a query, unless the project has done that.
func bestFirst(db *gorm.DB, rank ranking) *gorm.DB {
	stmt := db.Statement
	by, _ := stmt.Clauses["ORDER BY"].Expression.(clause.OrderBy)
	isFirst := stmt.RaiseErrorOnNotFound && len(by.Columns) == 1 && by.Columns[0] == clause.OrderByColumn{Column: clause.PrimaryColumn} // GORM's own
	if (len(by.Columns) > 0 || by.Expression != nil) && !isFirst {
		return db
	}
	db = db.Order(clause.OrderBy{Expression: rank})
	c := db.Statement.Clauses["ORDER BY"]
	c.Builder = orderIfRows
	db.Statement.Clauses["ORDER BY"] = c
	return db
}

// oneValue is how a query begins whose rows are no longer those of the table.
var oneValue = regexp.MustCompile(`(?is)^\s*SELECT\s+(DISTINCT\b|.*\b(count|sum|min|max|avg|total|group_concat|string_agg|array_agg|json_agg|jsonb_agg|bool_and|bool_or)\s*\()`)

// orderIfRows leaves our order out where there is none, as in a Count: PostgreSQL would complain. It decides that for every statement anew,
// because GORM runs a scope only once, and the project may go on with the same query.
func orderIfRows(c clause.Clause, b clause.Builder) {
	by, _ := c.Expression.(clause.OrderBy)
	if stmt, ok := b.(*gorm.Statement); ok {
		if _, isOurs := by.Expression.(ranking); isOurs {
			sofar := stmt.SQL.String()
			columns, _, _ := strings.Cut(sofar, " FROM ")
			_, isGrouped := stmt.Clauses["GROUP BY"]
			if isGrouped || oneValue.MatchString(columns) && !strings.Contains(strings.ToUpper(columns), " OVER") {
				return
			}
		}
	}
	_, _ = b.WriteString("ORDER BY ")
	by.Build(b)
}

// finds looks for each word with a pattern.
func (b *SimpleBackend) finds(words []string) (isFound, rank clause.Expression) {
	has, points := clause.Expr{}, clause.Expr{}
	for _, word := range words {
		has.SQL += " AND ?"
		has.Vars = append(has.Vars, lookup.Contains(word, "title", "body_text"))
		points.SQL += "CASE WHEN ? THEN 3 WHEN ? THEN 1 ELSE 0 END + "
		points.Vars = append(points.Vars, lookup.HasWord(word, "title"), lookup.Contains(word, "title"))
	}
	has.SQL = strings.TrimPrefix(has.SQL, " AND ")
	typed := strings.Join(words, " ")
	points.SQL += fmt.Sprintf("CASE WHEN ? THEN %d WHEN ? THEN %d ELSE 0 END", 2*len(words), len(words))
	points.Vars = append(points.Vars, lookup.Is(typed, "title"), lookup.Begins(typed, "title"))
	return has, points
}

// known is a plugin that tells which index belongs to a handle.
type known struct{ indexer atomic.Pointer[Indexer] }

func (*known) Name() string              { return "gotail:search" }
func (*known) Initialize(*gorm.DB) error { return nil }

// IndexerOf is the index that belongs to a handle, or nil in a program without gotail.New. GoTail keeps it in step with the content itself.
func IndexerOf(db *gorm.DB) *Indexer {
	if k, ok := db.Plugins[(*known)(nil).Name()].(*known); ok {
		return k.indexer.Load()
	}
	return nil
}

// Use makes x the index of db and of all handles that come from it.
func (x *Indexer) Use(db *gorm.DB) {
	k, ok := db.Plugins[(*known)(nil).Name()].(*known)
	if !ok {
		k = &known{}
		_ = db.Use(k) // the only error is that it was there already
	}
	k.indexer.Store(x)
}
