package trash

import (
	"errors"
	"fmt"
	"slices"
	"strings"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"gotail.org/internal/logs"
	"gotail.org/internal/refusal"
	"gotail.org/internal/stored"
	"gotail.org/internal/unique"
)

// Own are rows of a type in the project's code, such as a page type. Model is the struct that reads one.
type Own struct {
	Table
	Model any
}

// Refused is an error that one of the rows in a table is to blame for.
type Refused struct {
	Table
	Row int
	Err error
}

func (r *Refused) Error() string { return r.Err.Error() }
func (r *Refused) Unwrap() error { return r.Err }

// PutBack writes own, which are rows of e, and those that the database had deleted along with it, and lets others refer to them again. All
// of these may refer to each other, also in a circle: a team to its captain, and each player to the team. What was deleted along stays away
// when its place is taken, or when something else that it needs is gone. The log says so. An error is about one of own, which is called
// what, such as "page".
func (e *Entry) PutBack(tx *gorm.DB, what string, own ...Own) error {
	along := make([]Own, len(e.Belongings))
	for i, t := range e.Belongings {
		along[i].Table = t
	}
	write := func(isInParts bool) {
		for before := -1; count(own)+count(along) != before; {
			before = count(own) + count(along)
			own, along = refusedOf(tx, own, isInParts), refusedOf(tx, along, isInParts)
		}
	}
	write(false) // nearly always that is all
	toCome := slices.Concat(own, along)
	for i, t := range toCome {
		all, err := t.lacks(tx, toCome)
		if err != nil {
			continue // the next try says why the database refuses the rows
		}
		if i < len(own) {
			if title, err := inTrash(tx, all); err != nil {
				return err
			} else if title != "" {
				return refusal.New("This refers to “%s”, which is in the trash bin as well. Restore that first.", title)
			}
		}
		t.without(tx, all)
	}
	write(false)
	toCome = slices.Concat(own, along)
	for _, t := range toCome {
		if all, err := t.lacks(tx, toCome); err == nil {
			e.Referrers = append(e.Referrers, t.waiting(tx, all)...)
		}
	}
	write(false)
	write(true) // takes a statement for each row, so only when whole tables get no further
	for _, t := range own {
		if err := t.why(tx, what); err != nil {
			return err
		}
	}

	lost := map[string]int{}
	for _, t := range along {
		lost[t.Name] += len(t.Rows)
	}
	for _, t := range along {
		if n, isNew := lost[t.Name]; isNew {
			logs.Default().Warn("gotail trash: rows of the project could not come back", "of", e.Title, "table", t.Name, "rows", n, "error", t.Try(tx, nil))
			delete(lost, t.Name)
		}
	}
	for _, r := range e.Referrers {
		if lost, err := r.write(tx); err != nil {
			logs.Default().Warn("gotail trash: rows of the project could not refer to it again", "of", e.Title, "table", r.Name, "rows", lost, "error", err)
		}
	}
	return nil
}

// refusedOf writes what the database takes, and returns the rest.
func refusedOf(tx *gorm.DB, tables []Own, isInParts bool) (refused []Own) {
	for _, t := range tables {
		try := func(rows [][]stored.Value) error { return Table{t.Name, t.Columns, rows}.Try(tx, t.Model) }
		if isInParts {
			t.Rows = inParts(t.Rows, try)
		} else if try(t.Rows) == nil {
			continue
		}
		if len(t.Rows) > 0 {
			refused = append(refused, t)
		}
	}
	return refused
}

// inParts lets write have all rows, or else each half of them and so on, and returns those that it refuses.
func inParts(rows [][]stored.Value, write func(rows [][]stored.Value) error) (refused [][]stored.Value) {
	if len(rows) == 0 || write(rows) == nil {
		return nil
	}
	half := len(rows) / 2
	if half == 0 {
		return rows
	}
	first, second := inParts(rows[:half], write), inParts(rows[half:], write)
	if len(second) < len(rows)-half { // the first may have waited for these
		first = inParts(first, write)
	}
	return slices.Concat(first, second)
}

// why says for people what the database has against the rows: whether a value is taken, or no longer fits its field.
func (t Own) why(tx *gorm.DB, what string) error {
	err := t.Try(tx, t.Model)
	if err == nil || t.Model == nil {
		return err
	}
	for i := range t.Rows {
		value := func(column string) any { return t.get(i, column).Any() }
		if taken := unique.CheckStored(tx.Table(t.Name), t.Model, value, what); taken != nil {
			return &Refused{t.Table, i, taken}
		}
	}
	var refused interface{ SQLState() string }
	if errors.Is(err, errUnreadable) || errors.As(err, &refused) && strings.HasPrefix(refused.SQLState(), "22") {
		logs.Default().Warn("gotail trash: a value no longer fits its field", "table", t.Name, "error", err)
		return refusal.New("This cannot be restored: one of its fields has another type now, and the old value does not fit.")
	}
	if refused != nil && (refused.SQLState() == "23502" || refused.SQLState() == "23514") || strings.Contains(err.Error(), "NOT NULL constraint failed") || strings.Contains(err.Error(), "CHECK constraint failed") {
		logs.Default().Warn("gotail trash: a field has a rule that it did not have before", "table", t.Name, "error", err)
		return refusal.New("This cannot be restored: one of its fields has a new rule, and the old value breaks it.")
	}
	return err
}

// write fills the column again where it is still empty. It says how many rows the database refuses, and why.
func (r Referrers) write(tx *gorm.DB) (lost int, why error) {
	now, err := columnsOf(tx, r.Name)
	if err != nil {
		return len(r.Rows), err
	}
	var keys []clause.Column
	refers := slices.Clone(r.Columns)
	for _, c := range now {
		if at := slices.Index(refers, c.Name); at >= 0 && c.IsKey {
			keys, refers = append(keys, clause.Column{Name: c.Name}), slices.Delete(refers, at, at+1)
		}
	}
	if len(keys) == 0 || len(refers) != 1 {
		return len(r.Rows), errors.New("the table needs a primary key that does not refer to anything")
	}
	refused := inParts(r.Rows, func(rows [][]stored.Value) error {
		some := Table{r.Name, r.Columns, rows}
		err := tx.Transaction(func(tx *gorm.DB) error { return some.refer(tx, keys, refers[0], r.Empty) })
		if err != nil {
			why = err
		}
		return err
	})
	if len(refused) == 0 {
		return 0, nil
	}
	return len(refused), why
}

func (t Table) refer(tx *gorm.DB, keys []clause.Column, column, empty string) error {
	same, values := map[string][][]any{}, map[string]any{} // most rows refer to the same thing
	for i := range t.Rows {
		value := t.get(i, column).Any()
		id, name := make([]any, len(keys)), fmt.Sprintf("%#v", value)
		for at, key := range keys {
			id[at] = t.get(i, key.Name).Any()
		}
		same[name], values[name] = append(same[name], id), value
	}
	for name, ids := range same {
		for some := range slices.Chunk(ids, 500) {
			still := tx.Table(t.Name).Where("? IN ?", keys, some).Where("? IS NOT DISTINCT FROM ("+empty+")", clause.Column{Name: column})
			if err := still.UpdateColumn(column, values[name]).Error; err != nil {
				return err
			}
		}
	}
	return nil
}

func count(tables []Own) (rows int) {
	for _, t := range tables {
		rows += len(t.Rows)
	}
	return rows
}
