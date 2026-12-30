// Package together remembers which records the rows of one query refer to. What a template asks
// about one of them, its picture or its author, is then read for all of them at once.
package together

import (
	"context"
	"database/sql"
	"errors"
	"maps"
	"math"
	"reflect"
	"slices"
	"sync"
	"sync/atomic"
	"time"

	"gorm.io/gorm"
	"gorm.io/gorm/callbacks"

	"gotail.org/internal/lookup"
)

const (
	// fresh is how long an answer is used, for all visitors. Only changes that Lists does not notice
	// show up that late: those of another program, and those of a transaction that ends without a
	// new stamp of the site (see Store.SiteStamp in package page).
	fresh = time.Second
	// remembered is how long a list is known. It has to be longer than a visit takes on a busy server.
	// Otherwise every record would cost a query of its own just when there is no time for that.
	remembered = 10 * time.Second
	// longest keeps a query from reading much more than a template shows.
	longest = 100
	// Most is how many rows of one query are looked at, so that an export of a whole table is not slowed down.
	Most = 10_000

	pluginName = "gotail:together"
)

// Lists is the GORM plugin that looks at the rows of every query.
type Lists struct {
	tableOf func(t reflect.Type) string
	plans   sync.Map // reflect.Type -> Collect

	mu      sync.Mutex
	newest  map[record]*list
	answers map[question]answer // since the last tick
	before  map[question]answer // since the one before
	changes map[string]int      // by table, "" for SQL that may have changed any
	fresh   time.Duration
	ticking bool

	failure atomic.Pointer[error] // see LastFailure
}

type record struct {
	table string
	id    any
}

// list is the records that came with one query.
type list struct {
	ids   any // a slice, of the type of id in record
	until time.Time
}

type question struct {
	record
	from  string // the table that is read for it
	about any
}

type answer struct {
	value   any // nil when there is none
	changes int
	until   time.Time
}

// Use installs the plugin. tableOf returns the table that a type refers to, "" if it is no reference.
func Use(db *gorm.DB, tableOf func(t reflect.Type) string) error {
	if db.Plugins[pluginName] != nil {
		return nil
	}
	return db.Use(&Lists{
		tableOf: tableOf, newest: map[record]*list{}, answers: map[question]answer{}, changes: map[string]int{}, fresh: fresh,
	})
}

func (l *Lists) Name() string { return pluginName }

func (l *Lists) Initialize(db *gorm.DB) error {
	changed := func(db *gorm.DB) { Changed(db, db.Statement.Table) }
	anyChange := func(db *gorm.DB) { Changed(db, "") }
	const failures = pluginName + ":failures"
	on := db.Callback()
	return errors.Join(
		on.Query().After("gorm:query").Before("gorm:preload").Register(pluginName, l.note),
		on.Create().After("*").Register(pluginName, changed),
		on.Update().After("*").Register(pluginName, changed),
		on.Delete().After("*").Register(pluginName, changed),
		on.Raw().After("*").Register(pluginName, anyChange),
		// SQL that a project has written itself may be an UPDATE ... RETURNING.
		on.Row().After("*").Register(pluginName, func(db *gorm.DB) {
			if !built(db) {
				anyChange(db)
			}
		}),
		on.Query().After("*").Register(pluginName+":raw", func(db *gorm.DB) {
			if !built(db) {
				anyChange(db)
			}
		}),
		on.Query().After("*").Register(failures, l.noteFailure),
		on.Row().After("*").Register(failures, l.noteFailure),
		on.Raw().After("*").Register(failures, l.noteFailure),
		on.Create().After("*").Register(failures, l.noteFailure),
		on.Update().After("*").Register(failures, l.noteFailure),
		on.Delete().After("*").Register(failures, l.noteFailure),
	)
}

// built reports whether GORM has made the query itself.
func built(db *gorm.DB) bool {
	_, ok := db.Statement.Clauses["SELECT"]
	return ok
}

// noteFailure keeps why a query has failed. That there is no such row is an answer, and nobody misses one that was cancelled.
func (l *Lists) noteFailure(db *gorm.DB) {
	err := db.Error
	if row, ok := db.Statement.Dest.(*sql.Row); ok && err == nil { // Row gives its error only to whoever scans it
		err = row.Err()
	}
	if err != nil && !errors.Is(err, gorm.ErrRecordNotFound) && !errors.Is(db.Statement.Context.Err(), context.Canceled) {
		l.failure.Store(&err)
	}
}

// LastFailure is the error of the last query that has failed, or nil, and another pointer after each one. What is made while
// it changes may lack something: a template leaves out what it cannot read, and the project's own code may not look for an error.
func LastFailure(db *gorm.DB) *error {
	if l, _ := db.Plugins[pluginName].(*Lists); l != nil {
		return l.failure.Load()
	}
	return nil
}

// First is lookup.First for one ID of a list, and reads the other rows of the list with it. A hook
// of the model runs on the copy that this visitor gets, because it may do anything with a record.
func First(db *gorm.DB, dest any, id uint) error {
	to := reflect.ValueOf(dest).Elem()
	for to.Kind() == reflect.Pointer {
		to = to.Elem()
	}
	stmt := gorm.Statement{DB: db}
	if err := stmt.Parse(to.Addr().Interface()); err != nil {
		return err
	}
	key := stmt.Schema.PrioritizedPrimaryField
	if key == nil || !key.FieldType.ConvertibleTo(reflect.TypeFor[uint]()) || uint64(id) > math.MaxInt64 || !CanCopy(to.Type()) {
		return lookup.First(db, dest, id)
	}
	others := func() []uint { return Listed(db, stmt.Schema.Table, id) }
	row, ok, err := Find(db, stmt.Schema.Table, id, others, stmt.Table, to.Type(), func(ids []uint) (map[uint]reflect.Value, error) {
		rows := reflect.New(reflect.SliceOf(to.Type()))
		if err := db.Session(&gorm.Session{SkipHooks: true}).Find(rows.Interface(), ids).Error; err != nil {
			return nil, err
		}
		found := make(map[uint]reflect.Value, len(ids))
		for i := range rows.Elem().Len() {
			row := rows.Elem().Index(i)
			found[key.ReflectValueOf(db.Statement.Context, row).Convert(reflect.TypeFor[uint]()).Interface().(uint)] = row
		}
		return found, nil
	})
	if err == nil && !ok {
		err = gorm.ErrRecordNotFound
	}
	if err != nil {
		return err
	}
	Copy(to, row)
	if hook, ok := to.Addr().Interface().(callbacks.AfterFindInterface); ok {
		return hook.AfterFind(db.Session(&gorm.Session{NewDB: true}))
	}
	return nil
}

// Listed returns the other records that a query has brought together with this one, beginning with
// those that come after it.
func Listed[ID comparable](db *gorm.DB, table string, id ID) (others []ID) {
	l, _ := db.Plugins[pluginName].(*Lists)
	if l == nil {
		return nil
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	if all := l.newest[record{table, id}]; all != nil && time.Now().Before(all.until) {
		ids := all.ids.([]ID)
		at := slices.Index(ids, id)
		others = slices.Concat(ids[at+1:], ids[:at])
	}
	return others
}

// Find returns what read finds for id, a record of table. When that is not known, it asks read about
// the others as well. from is the table that read looks at, and about tells its questions apart.
func Find[ID comparable, V any](db *gorm.DB, table string, id ID, others func() []ID, from string, about any, read func(ids []ID) (map[ID]V, error)) (found V, ok bool, err error) {
	l, _ := db.Plugins[pluginName].(*Lists)
	if l == nil {
		rows, err := read([]ID{id})
		found, ok = rows[id]
		return found, ok, err
	}
	ask := func(id ID) question { return question{record{table, id}, from, about} }
	l.mu.Lock()
	known, ok := l.answer(ask(id))
	count := l.changes[from] + l.changes[""]
	l.mu.Unlock()
	if ok {
		found, ok = known.value.(V)
		return found, ok, nil
	}

	ids, now := []ID{id}, time.Now()
	wanted := map[ID]bool{id: true}
	more := others()
	l.mu.Lock()
	for _, other := range more {
		if _, ok := l.answer(ask(other)); !ok && !wanted[other] {
			wanted[other] = true
			ids = append(ids, other)
		}
	}
	l.mu.Unlock() // read may ask for other records
	rows, err := read(ids)
	if err != nil && len(ids) > 1 { // maybe because of another record
		ids = ids[:1]
		rows, err = read(ids)
	}
	if err != nil {
		return found, false, err
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	for _, id := range ids {
		a := answer{changes: count, until: now.Add(l.fresh)}
		if row, ok := rows[id]; ok {
			a.value = row
		}
		l.answers[ask(id)] = a
	}
	l.tickLater()
	found, ok = rows[id]
	return found, ok, nil
}

func (l *Lists) answer(q question) (answer, bool) {
	known, ok := l.answers[q]
	if !ok {
		known, ok = l.before[q]
	}
	return known, ok && known.changes == l.changes[q.from]+l.changes[""] && time.Now().Before(known.until)
}

// Changed counts a change of a table that db has just made. "" stands for any table.
func Changed(db *gorm.DB, table string) {
	if l, _ := db.Plugins[pluginName].(*Lists); l != nil {
		l.mu.Lock()
		defer l.mu.Unlock()
		l.changes[table]++
	}
}

// Note says that these records are going to be shown together.
func Note[ID comparable](db *gorm.DB, table string, ids []ID) {
	l, _ := db.Plugins[pluginName].(*Lists)
	if l == nil {
		return
	}
	ids = ids[:min(len(ids), Most)]
	seen := make(map[ID]bool, len(ids))
	ids = slices.DeleteFunc(ids, func(id ID) bool {
		again := seen[id]
		seen[id] = true
		return again
	})
	if len(ids) < 2 {
		return
	}
	for some := range slices.Chunk(ids, longest) {
		made := &list{ids: some, until: time.Now().Add(remembered)}
		l.mu.Lock() // not for all of them, because others are waiting
		for _, id := range some {
			l.newest[record{table, id}] = made
		}
		l.tickLater()
		l.mu.Unlock()
	}
}

func (l *Lists) note(db *gorm.DB) {
	rows := db.Statement.ReflectValue
	if db.Error != nil || db.RowsAffected < 1 {
		return
	}
	switch rows.Kind() {
	case reflect.Slice:
		if rows.Len() > Most {
			rows = rows.Slice(0, Most)
		}
	case reflect.Struct: // one row can refer to several others as well
	default:
		return
	}
	collect := l.plan(rows.Type())
	if collect == nil {
		return
	}
	refs := map[string][]uint{}
	collect(rows, func(table string, id uint) { refs[table] = append(refs[table], id) })
	for table, ids := range refs {
		Note(db, table, ids)
	}
}

// tickLater makes sure that what is too old goes, also when nobody comes any more.
func (l *Lists) tickLater() {
	if !l.ticking {
		l.ticking = true
		time.AfterFunc(l.fresh, l.tick)
	}
}

func (l *Lists) tick() {
	l.mu.Lock()
	defer l.mu.Unlock()
	now := time.Now()
	l.before, l.answers = l.answers, map[question]answer{}
	maps.DeleteFunc(l.newest, func(_ record, old *list) bool { return now.After(old.until) })
	if len(l.newest) == 0 {
		l.newest = map[record]*list{} // the old map keeps the room for all that it ever had
	}
	l.ticking = false
	if len(l.newest)+len(l.before) > 0 {
		l.tickLater()
	}
}

// Collect finds the references in a value.
type Collect func(v reflect.Value, add func(table string, id uint))

func (l *Lists) plan(t reflect.Type) Collect {
	if known, ok := l.plans.Load(t); ok {
		return known.(Collect)
	}
	made := CollectorOf(t, l.reference)
	l.plans.Store(t, made)
	return made
}

func (l *Lists) reference(t reflect.Type) Collect {
	if l.tableOf(t) == "" {
		return nil
	}
	return func(v reflect.Value, add func(string, uint)) {
		if id := v.Uint(); id != 0 {
			add(l.tableOf(t), uint(id))
		}
	}
}

// CollectorOf looks for references anywhere in a type: reference returns nil for a type that is none. The result is nil for a type
// without any. The models of an application lead to each other in millions of ways, so every type is looked at only once.
func CollectorOf(t reflect.Type, reference func(t reflect.Type) Collect) Collect {
	all := map[reflect.Type]*node{}
	root := nodeOf(t, reference, all)
	for isDone := false; !isDone; {
		isDone = true
		for _, n := range all {
			if !n.leads && slices.ContainsFunc(n.inside, func(f field) bool { return f.leads }) {
				n.leads, isDone = true, false
			}
		}
	}
	if !root.leads {
		return nil
	}
	for _, n := range all {
		n.inside = slices.DeleteFunc(n.inside, func(f field) bool { return !f.leads })
	}
	return func(v reflect.Value, add func(string, uint)) { root.collect(v, add, nil) }
}

// node is a type that CollectorOf has looked at.
type node struct {
	collectOwn Collect // of a reference
	inside     []field
	leads      bool // to a reference
}

// field is one of a struct, or what a pointer, a slice, an array or a map has inside.
type field struct {
	index int
	*node
}

func nodeOf(t reflect.Type, reference func(t reflect.Type) Collect, all map[reflect.Type]*node) *node {
	if known := all[t]; known != nil {
		return known
	}
	n := &node{collectOwn: reference(t)}
	n.leads = n.collectOwn != nil
	all[t] = n
	switch {
	case n.leads:
	case t.Kind() == reflect.Pointer || t.Kind() == reflect.Slice || t.Kind() == reflect.Array || t.Kind() == reflect.Map:
		n.inside = []field{{node: nodeOf(t.Elem(), reference, all)}}
	case t.Kind() == reflect.Struct:
		for i := range t.NumField() {
			if f := t.Field(i); f.IsExported() {
				n.inside = append(n.inside, field{i, nodeOf(f.Type, reference, all)})
			}
		}
	}
	return n
}

// collect calls add for the references in v, to which these pointers have led.
func (n *node) collect(v reflect.Value, add func(table string, id uint), pointers []uintptr) {
	switch {
	case n.collectOwn != nil:
		n.collectOwn(v, add)
	case v.Kind() == reflect.Struct:
		for _, f := range n.inside {
			f.collect(v.Field(f.index), add, pointers)
		}
	case v.Kind() == reflect.Map:
		for _, one := range v.Seq2() {
			n.inside[0].collect(one, add, pointers)
		}
	case v.Kind() != reflect.Pointer:
		for i := range v.Len() {
			n.inside[0].collect(v.Index(i), add, pointers)
		}
	case !v.IsNil() && !slices.Contains(pointers, v.Pointer()): // a value can lead to itself
		n.inside[0].collect(v.Elem(), add, append(slices.Clip(pointers), v.Pointer()))
	}
}
