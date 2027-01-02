package search_test

import (
	"context"
	"fmt"
	"testing"

	"gotail.org/core/search"
)

// overtaken is an index in which somebody else has the next text there first.
type overtaken struct {
	*search.SimpleBackend
	first func()
}

func (o *overtaken) before() {
	if first := o.first; first != nil {
		o.first = nil
		first()
	}
}

func (o *overtaken) Index(ctx context.Context, entries ...search.Entry) error {
	o.before()
	return o.SimpleBackend.Index(ctx, entries...)
}

func (o *overtaken) Remove(ctx context.Context, contentType string, ids ...uint) error {
	o.before()
	return o.SimpleBackend.Remove(ctx, contentType, ids...)
}

// Two save the same entry at the same moment. The first one has read its text, and writes that when the second one is done already.
func TestTheNewestTextIsInTheIndex(t *testing.T) {
	u := newUnheard(t)
	backend := &overtaken{SimpleBackend: search.NewSimpleBackend(u.db)}
	first := search.NewIndexer(u.Store, backend)
	ship, author := &idxShip{Name: "Marie"}, &idxAuthor{Name: "Ada"} // an author does not say when it was changed
	u.must(u.db.Create(ship).Error, u.db.Create(author).Error)
	for _, step := range []struct {
		table  string
		second func() error
		want   string
	}{
		{"idx_ships", func() error { return u.db.Model(ship).Update("name", "Anna").Error }, "[idx_ships 1 Anna: ]"},
		{"idx_ships", func() error { return u.db.Unscoped().Delete(ship).Error }, "[]"},
		{"idx_ships", func() error { return u.db.Create(&idxShip{ID: 1, Name: "Inga"}).Error }, "[idx_ships 1 Inga: ]"},
		{"idx_authors", func() error { return u.db.Model(author).Update("name", "Bo").Error }, "[idx_authors 1 Bo:  idx_ships 1 Inga: ]"},
	} {
		backend.first = func() {
			u.must(step.second(), u.indexer.RowsChanged(t.Context(), step.table, []uint{1}))
		}
		u.must(first.RowsChanged(t.Context(), step.table, []uint{1, 1}))
		if got := fmt.Sprint(u.index()); got != step.want {
			t.Errorf("the index has %s, want %s", got, step.want)
		}
	}
}
