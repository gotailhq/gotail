package together_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"math/big"
	"reflect"
	"slices"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"gorm.io/gorm"

	"gotail.org/core/media"
	"gotail.org/core/page"
	"gotail.org/core/streamfield"
	"gotail.org/internal/testutil"
	"gotail.org/internal/together"
)

type writerRef uint

type writer struct {
	ID    uint
	Name  string
	Tutor writerRef
}

type extra struct{ Second *writerRef }

type book struct {
	ID       uint
	Writer   writerRef
	Extra    extra              `gorm:"embedded"`
	Guests   []writerRef        `gorm:"serializer:json"`
	Chapters []chapter          `gorm:"serializer:json"`
	Shelves  map[string]chapter `gorm:"serializer:json"`
	Notes    map[string]any     `gorm:"serializer:json"`
	Weight   *float64
}

type chapter struct {
	Title  string
	Writer writerRef
	Parts  []chapter
}

func library(t *testing.T, writers int) (db *gorm.DB, asked func() int) {
	t.Helper()
	db = testutil.NewTestDB(t, &writer{}, &book{})
	tableOf := func(t reflect.Type) string {
		if t == reflect.TypeFor[writerRef]() {
			return "writers"
		}
		return ""
	}
	if err := errors.Join(together.Use(db, tableOf), together.Use(db, tableOf)); err != nil {
		t.Fatal(err)
	}
	for i := range writers {
		db.Create(&writer{Name: fmt.Sprint("Writer ", i+1)})
	}
	var n atomic.Int64
	err := db.Callback().Query().After("gorm:query").Register("count", func(q *gorm.DB) {
		if q.Statement.Table == "writers" {
			n.Add(1)
		}
	})
	if err != nil {
		t.Fatal(err)
	}
	return db, func() int { return int(n.Swap(0)) }
}

func name(t *testing.T, db *gorm.DB, id writerRef) string {
	t.Helper()
	var w writer
	if err := together.First(db, &w, uint(id)); err != nil {
		t.Errorf("writer %d: %v", id, err)
	}
	return w.Name
}

func TestOneQueryForAList(t *testing.T) {
	db, asked := library(t, 250)
	for i := range 250 {
		db.Create(&book{Writer: writerRef(i + 1)})
	}
	for _, length := range []int{1, 3, 100, 250} {
		var books []book
		db.Order("id").Limit(length).Find(&books)
		together.Changed(db, "")
		for range 2 {
			for _, b := range books {
				if got, want := name(t, db, b.Writer), fmt.Sprint("Writer ", b.Writer); got != want {
					t.Errorf("%d books: got %q, want %q", length, got, want)
				}
			}
		}
		if got, want := asked(), (length+99)/100; got != want {
			t.Errorf("%d books: %d queries, want %d", length, got, want)
		}
	}
}

func TestOneQueryForAllThatOneRowRefersTo(t *testing.T) {
	db, asked := library(t, 9)
	db.Create(&book{Writer: 1, Extra: extra{new(writerRef(2))}, Guests: []writerRef{3, 4, 5}})
	for how, read := range map[string]func(b *book){
		"First": func(b *book) { db.First(b) },
		"Find": func(b *book) {
			var books []book
			db.Find(&books)
			*b = books[0]
		},
	} {
		var b book
		read(&b)
		together.Changed(db, "")
		for _, id := range append([]writerRef{b.Writer, *b.Extra.Second}, b.Guests...) {
			if got, want := name(t, db, id), fmt.Sprint("Writer ", id); got != want {
				t.Errorf("%s: got %q, want %q", how, got, want)
			}
		}
		if got := asked(); got != 1 {
			t.Errorf("%s: %d queries for the writers of one book, want 1", how, got)
		}
	}
}

func TestReferencesAreFoundWhereverTheyAre(t *testing.T) {
	db, asked := library(t, 9)
	second := writerRef(2)
	db.Create(&book{Writer: 1, Extra: extra{&second}, Guests: []writerRef{3, 4}, Chapters: []chapter{{Writer: 5}, {Title: "none", Parts: []chapter{{Writer: 7}}}}, Shelves: map[string]chapter{"north": {Writer: 8}, "south": {}}})
	db.Create(&book{Writer: 6})
	db.Create(&writer{Name: "Pupil", Tutor: 7})
	db.Create(&writer{Name: "Pupil", Tutor: 8})

	var books []*book
	db.Order("id").Find(&books)
	for id := range writerRef(8) {
		name(t, db, id+1)
	}
	if n := asked(); n != 1 {
		t.Errorf("a list of pointers: %d queries, want 1", n)
	}

	var some []struct{ Writer writerRef } // what a project selects itself
	db.Model(&book{}).Find(&some)
	together.Changed(db, "")
	name(t, db, 1)
	name(t, db, 6)
	if n := asked(); n != 1 {
		t.Errorf("a type of its own: %d queries, want 1", n)
	}

	var ids []writerRef
	db.Model(&book{}).Pluck("writer", &ids)
	together.Changed(db, "")
	name(t, db, 1)
	name(t, db, 6)
	if n := asked(); n != 1 {
		t.Errorf("the field alone: %d queries, want 1", n)
	}

	var pupils []writer
	db.Where("tutor > 0").Find(&pupils)
	asked()
	name(t, db, pupils[0].Tutor)
	name(t, db, pupils[1].Tutor)
	if n := asked(); n != 1 {
		t.Errorf("writers of writers: %d queries, want 1", n)
	}
}

type (
	pair[T any]  struct{ A, B *T }
	eight[T any] = pair[pair[pair[pair[pair[pair[pair[pair[T]]]]]]]]
	person       struct {
		Tutor   writerRef
		Friends []*person
	}
)

// An application that gets GoTail may have a hundred models that refer to each other. Here 2^64 ways lead to the last type.
func TestEveryTypeIsLookedAtOnce(t *testing.T) {
	looked := 0
	collector := func(t reflect.Type) together.Collect {
		return together.CollectorOf(t, func(t reflect.Type) together.Collect {
			if looked++; t != reflect.TypeFor[writerRef]() {
				return nil
			}
			return func(v reflect.Value, add func(string, uint)) { add("writers", uint(v.Uint())) }
		})
	}
	if collector(reflect.TypeFor[eight[eight[eight[eight[eight[eight[eight[eight[string]]]]]]]]]()) != nil || looked > 200 {
		t.Errorf("%d types were looked at", looked)
	}
	var found []uint
	add := func(_ string, id uint) { found = append(found, id) }
	three := writerRef(3)
	collector(reflect.TypeFor[eight[writerRef]]())(reflect.ValueOf(eight[writerRef]{B: &pair[pair[pair[pair[pair[pair[pair[writerRef]]]]]]]{
		A: &pair[pair[pair[pair[pair[pair[writerRef]]]]]]{A: &pair[pair[pair[pair[pair[writerRef]]]]]{B: &pair[pair[pair[pair[writerRef]]]]{
			A: &pair[pair[pair[writerRef]]]{A: &pair[pair[writerRef]]{B: &pair[writerRef]{A: &three}}}}}}}}), add)
	ada, yann := &person{Tutor: 4}, &person{Tutor: 5}
	ada.Friends, yann.Friends = []*person{yann, ada}, []*person{ada}
	collector(reflect.TypeFor[*person]())(reflect.ValueOf(ada), add) // friends of friends have no end
	if !slices.Equal(found, []uint{3, 4, 5}) {
		t.Errorf("found %v, want 3, 4 and 5", found)
	}
}

func TestAChangeIsSeenAtOnce(t *testing.T) {
	db, _ := library(t, 3)
	for i := range 3 {
		db.Create(&book{Writer: writerRef(i + 1)})
	}
	var books []book
	db.Find(&books)
	var returned []writer
	const returning = "UPDATE writers SET name = ? WHERE id = 2 RETURNING *"
	for i, change := range []func(name string) error{
		func(n string) error { return db.Raw(returning, n).Scan(&returned).Error },
		func(n string) error { return db.Raw(returning, n).Find(&returned).Error },
		func(n string) error { return db.Raw(returning, n).First(&writer{}).Error },
		func(n string) error { return db.Model(&writer{ID: 2}).Update("name", n).Error },
		func(n string) error { return db.Save(&writer{ID: 2, Name: n}).Error },
		func(n string) error { return db.Exec("UPDATE writers SET name = ? WHERE id = 2", n).Error },
		func(n string) error {
			return db.Transaction(func(tx *gorm.DB) error { return tx.Table("writers").Where("id = 2").Update("name", n).Error })
		},
		func(n string) error {
			return errors.Join(db.Delete(&writer{ID: 2}).Error, db.Create(&writer{ID: 2, Name: n}).Error)
		},
	} {
		name(t, db, 1) // reads all three
		want := fmt.Sprint("Name ", i)
		if err := change(want); err != nil {
			t.Fatal(err)
		}
		if got := name(t, db, 2); got != want {
			t.Errorf("change %d: got %q, want %q", i, got, want)
		}
	}
	db.Delete(&writer{ID: 3})
	if err := together.First(db, &writer{}, 3); !errors.Is(err, gorm.ErrRecordNotFound) {
		t.Errorf("a deleted writer: %v", err)
	}
}

func TestTheLastFailure(t *testing.T) {
	db, _ := library(t, 1)
	gone := func() *gorm.DB { return db.Table("nowhere") }
	left, leave := context.WithCancel(t.Context())
	leave()
	var n int64
	for name, tc := range map[string]struct {
		ask    func()
		failed bool
	}{
		"Find":                {func() { gone().Find(&[]writer{}) }, true},
		"Row":                 {func() { _ = gone().Row().Scan(&n) }, true},
		"Rows":                {func() { _, _ = gone().Rows() }, true},
		"Raw":                 {func() { db.Raw("SELECT id FROM nowhere").Scan(&n) }, true},
		"Exec":                {func() { db.Exec("DELETE FROM nowhere") }, true},
		"Create":              {func() { gone().Create(&writer{}) }, true},
		"Update":              {func() { gone().Where("id = 1").Update("name", "Ada") }, true},
		"Delete":              {func() { gone().Where("id = 1").Delete(nil) }, true},
		"an answer":           {func() { db.Find(&[]writer{}) }, false},
		"an answer to Row":    {func() { _ = db.Table("writers").Select("id").Row().Scan(&n) }, false},
		"no such writer":      {func() { db.First(&writer{}, 99) }, false},
		"nobody waits by now": {func() { db.WithContext(left).Find(&[]writer{}) }, false},
	} {
		before := together.LastFailure(db)
		tc.ask()
		if last := together.LastFailure(db); (last != before) != tc.failed || tc.failed && *last == nil {
			t.Errorf("%s: it has failed: %v, want %v", name, last != before, tc.failed)
		}
	}
}

func TestAnotherProgramIsNoticedSoon(t *testing.T) {
	db, asked := library(t, 3)
	together.SetFresh(db, 200*time.Millisecond)
	other, err := gorm.Open(db.Dialector, &gorm.Config{Logger: db.Logger})
	if err != nil {
		t.Fatal(err)
	}
	if pool, err := other.DB(); err == nil {
		defer pool.Close()
	}
	together.Note(db, "writers", []uint{1, 2, 3})
	name(t, db, 1)
	if err := other.Model(&writer{ID: 2}).Update("name", "Changed").Error; err != nil {
		t.Fatal(err)
	}
	for end := time.Now().Add(2 * time.Second); name(t, db, 2) != "Changed"; time.Sleep(20 * time.Millisecond) {
		if time.Now().After(end) {
			t.Fatal("the change is not seen")
		}
	}
	if n := asked(); n != 2 {
		t.Errorf("%d queries, want one before and one after", n)
	}
}

func TestEveryoneGetsACopy(t *testing.T) {
	db, _ := library(t, 2)
	together.Note(db, "writers", []uint{1, 2})
	var first, second writer
	if err := errors.Join(together.First(db, &first, 1), together.First(db, &second, 1)); err != nil {
		t.Fatal(err)
	}
	first.Name = "Changed"
	if pointer := new(writer); together.First(db, &pointer, 1) != nil || pointer.Name != "Writer 1" || second.Name != "Writer 1" {
		t.Errorf("a change of the first is in the others: %+v, %+v", second, pointer)
	}

	weight := 1.5
	stored := book{ID: 1, Writer: 1, Extra: extra{new(writerRef)}, Guests: []writerRef{2}, Weight: &weight,
		Chapters: []chapter{{Title: "One", Parts: []chapter{{Title: "Part"}}}}, Notes: map[string]any{"by": []any{"Ada"}, "in": map[string]any{"town": "Harbour"}}}
	db.Create(&stored)
	db.Create(&book{ID: 2})
	want, _ := json.Marshal(stored)
	together.Note(db, "books", []uint{1, 2})
	for range 2 {
		var b book
		if err := together.First(db, &b, 1); err != nil {
			t.Fatal(err)
		}
		if got, _ := json.Marshal(b); string(got) != string(want) {
			t.Errorf("got %s, want %s", got, want)
		}
		b.Guests[0], *b.Weight, *b.Extra.Second = 9, 9, 9
		b.Chapters[0].Parts[0].Title = "Changed"
		b.Chapters = append(b.Chapters[:0], chapter{Title: "Changed"})
		b.Notes["by"].([]any)[0], b.Notes["in"].(map[string]any)["town"], b.Notes["new"] = "Yann", "Sea", true
	}
}

type branch struct {
	Name     string
	Branches []*branch
	ByName   map[string]branch
	Opened   *time.Time
	Any      any
	Two      [2][]string
}

func TestCopy(t *testing.T) {
	opened := time.Now()
	leaf := &branch{Name: "leaf"}
	tree := branch{Name: "root", Branches: []*branch{leaf, nil}, ByName: map[string]branch{"leaf": *leaf}, Opened: &opened,
		Any: map[string]any{"list": []any{1, "two", nil, leaf}}, Two: [2][]string{{"a"}, nil}}
	var copied sync.WaitGroup
	for range 4 { // the first ones make the plan at the same time
		copied.Go(func() {
			var own branch
			together.Copy(reflect.ValueOf(&own).Elem(), reflect.ValueOf(tree))
			if !reflect.DeepEqual(own, tree) {
				t.Errorf("got %+v, want %+v", own, tree)
			}
			own.Branches[0].Name, own.ByName["leaf"], own.Two[0][0] = "Changed", branch{}, "Changed"
			own.Any.(map[string]any)["list"].([]any)[3].(*branch).Name = "Changed"
			*own.Opened = time.Time{}
		})
	}
	copied.Wait()
	if leaf.Name != "leaf" || tree.ByName["leaf"].Name != "leaf" || tree.Two[0][0] != "a" || opened.IsZero() {
		t.Errorf("the changes are in the original: %+v", tree)
	}
}

// decimal hides a number like the package that many shops use.
type decimal struct {
	value *big.Int
	exp   int32
}

func TestCanCopy(t *testing.T) {
	for _, one := range []struct {
		of  any
		can bool
	}{
		{writer{}, true}, {book{}, true}, {branch{}, true}, {map[string][]time.Time{}, true}, {decimal{}, true}, {struct{ Price *decimal }{}, true},
		{page.BasePage{}, true}, {media.Image{}, true}, {gorm.DeletedAt{}, true}, {json.RawMessage{}, true},
		{struct{ Body streamfield.Schema[noBlocks] }{}, true},
		{struct{ memo map[string]int }{}, false}, {struct{ Inner []struct{ next *writer } }{}, false}, {struct{ Do func() }{}, false},
		{struct{ Number *big.Int }{}, false}, {struct{ DB *gorm.DB }{}, false}, {struct{ any }{}, false}, {[2]struct{ list []int }{}, false},
	} {
		if got := together.CanCopy(reflect.TypeOf(one.of)); got != one.can {
			t.Errorf("%T: %v", one.of, got)
		}
	}
}

type noBlocks struct{}

func (noBlocks) Blocks() []streamfield.Block { return nil }

func BenchmarkCopy(b *testing.B) {
	from := reflect.ValueOf(book{Guests: make([]writerRef, 5), Chapters: make([]chapter, 20), Notes: map[string]any{"by": "Ada"}})
	to := reflect.New(from.Type()).Elem()
	for b.Loop() {
		together.Copy(to, from)
	}
}

func TestOneBadIDSpoilsNoOther(t *testing.T) {
	db, _ := library(t, 2)
	together.Note(db, "writers", []uint{1, math.MaxUint, 2, 77})
	if got := name(t, db, 1) + name(t, db, 2); got != "Writer 1Writer 2" {
		t.Errorf("got %q", got)
	}
	for _, id := range []uint{0, 77, math.MaxUint} {
		w := writer{Name: "as it was"}
		if err := together.First(db, &w, id); !errors.Is(err, gorm.ErrRecordNotFound) || w.Name != "as it was" {
			t.Errorf("writer %d: %v, %+v", id, err, w)
		}
	}

	broken := errors.New("broken")
	read := func(ids []uint) (map[uint]string, error) {
		if slices.Contains(ids, 2) {
			return nil, broken
		}
		return map[uint]string{1: "one"}, nil
	}
	others := func() []uint { return together.Listed(db, "writers", uint(1)) }
	if len(others()) == 0 {
		t.Error("the list is not known")
	}
	if got, ok, err := together.Find(db, "writers", 1, others, "writers", "x", read); got != "one" || !ok || err != nil {
		t.Errorf("a record beside a broken one: %q, %v, %v", got, ok, err)
	}
	if _, ok, err := together.Find(db, "writers", 2, others, "writers", "x", read); ok || !errors.Is(err, broken) {
		t.Errorf("the broken one: %v, %v", ok, err)
	}
}

// pupil has a hook that asks for another pupil, and one that points back at him.
type pupil struct {
	ID     uint
	Name   string
	Friend uint
	Path   string   `gorm:"-"`
	Things []*thing `gorm:"serializer:json"`
	seen   map[string]bool
}

type thing struct {
	Name  string
	Owner *pupil `json:"-"`
}

func (p *pupil) AfterFind(tx *gorm.DB) error {
	p.seen, p.Path = map[string]bool{}, p.Name
	for _, t := range p.Things {
		t.Owner = p
	}
	if p.Friend == 0 {
		return nil
	}
	var friend pupil
	err := together.First(tx.Session(&gorm.Session{NewDB: true}), &friend, p.Friend)
	p.Path = friend.Path + "/" + p.Name
	return err
}

type teacher struct {
	ID    uint
	Name  string
	Above uint
	Shown string        `gorm:"-"`
	Posts []teacherPost `gorm:"serializer:json"`
}

type teacherPost struct {
	Of *teacher `json:"-"`
}

type languageKey struct{}

func (p *teacher) AfterFind(tx *gorm.DB) error {
	for i := range p.Posts {
		p.Posts[i].Of = p
	}
	p.Shown = fmt.Sprint(p.Name, tx.Statement.Context.Value(languageKey{}))
	if p.Above == 0 {
		return nil
	}
	return together.First(tx, &teacher{}, p.Above)
}

// The hook asks for another one of the list, points back, and looks at the visitor's context.
func TestAHookRunsForEachVisitor(t *testing.T) {
	db, _ := library(t, 1)
	if err := db.AutoMigrate(&teacher{}); err != nil {
		t.Fatal(err)
	}
	db.Create(&teacher{Name: "Ada", Posts: make([]teacherPost, 2)})
	db.Create(&teacher{Name: "Yann", Above: 1})
	var lists atomic.Int64
	_ = db.Callback().Query().After("gorm:query").Register("lists", func(q *gorm.DB) {
		if q.Statement.Table == "teachers" {
			lists.Add(1)
		}
	})
	together.Note(db, "teachers", []uint{1, 2})
	for _, language := range []string{"de", "en"} {
		tongue := db.WithContext(context.WithValue(context.Background(), languageKey{}, language))
		var ada, yann teacher
		if err := errors.Join(together.First(tongue, &yann, 2), together.First(tongue, &ada, 1)); err != nil {
			t.Fatal(err)
		}
		if ada.Shown != "Ada"+language || yann.Shown != "Yann"+language || ada.Posts[1].Of != &ada {
			t.Errorf("%s: got %+v, %+v", language, ada, yann)
		}
	}
	if n := lists.Load(); n != 1 {
		t.Errorf("%d queries, want 1", n)
	}
}

func TestAModelWithHiddenPartsIsReadAlone(t *testing.T) {
	db, _ := library(t, 1)
	if err := db.AutoMigrate(&pupil{}); err != nil {
		t.Fatal(err)
	}
	db.Create(&pupil{Name: "Ada", Things: []*thing{{Name: "Compass"}}})
	db.Create(&pupil{Name: "Yann", Friend: 1})
	together.Note(db, "pupils", []uint{1, 2})
	var ada, yann, again pupil
	if err := errors.Join(together.First(db, &yann, 2), together.First(db, &ada, 1), together.First(db, &again, 1)); err != nil {
		t.Fatal(err)
	}
	ada.seen["door"] = true
	if yann.Path != "Ada/Yann" || again.seen["door"] || ada.Things[0].Owner.Name != "Ada" {
		t.Errorf("got %+v, %+v, %+v", yann, ada, again)
	}
}

func TestOnlyTheStartOfAnExportIsNoted(t *testing.T) {
	db, asked := library(t, 1)
	ids := make([]uint, 100_000)
	for i := range ids {
		ids[i] = uint(i + 1)
	}
	together.Note(db, "writers", ids)
	for _, id := range []uint{1, 2, 9_999, 10_000, 10_001, 10_002} {
		_ = together.First(db, &writer{}, id)
	}
	if n := asked(); n != 4 { // two for the lists of the first four, and one for each of the others
		t.Errorf("%d queries, want 4", n)
	}
}

func TestWithoutThePlugin(t *testing.T) {
	db := testutil.NewTestDB(t, &writer{})
	db.Create(&writer{Name: "Alone"})
	together.Note(db, "writers", []uint{1, 2})
	if got := name(t, db, 1); got != "Alone" {
		t.Errorf("got %q", got)
	}
}

func TestManyAtOnce(t *testing.T) {
	db, _ := library(t, 20)
	for i := range 20 {
		db.Create(&book{Writer: writerRef(i + 1)})
	}
	var visitors sync.WaitGroup
	for i := range 8 {
		visitors.Go(func() {
			for range 10 {
				var books []book
				if err := db.Offset(i).Limit(12).Order("id").Find(&books).Error; err != nil {
					t.Error(err)
				}
				for _, b := range books {
					if got, want := name(t, db, b.Writer), fmt.Sprint("Writer ", b.Writer); got != want {
						t.Errorf("got %q, want %q", got, want)
					}
				}
				if i == 0 {
					db.Model(&writer{ID: 1}).Update("tutor", 2)
				}
			}
		})
	}
	visitors.Wait()
}
