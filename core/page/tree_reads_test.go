package page_test

import (
	"context"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"gorm.io/gorm"
	"gorm.io/gorm/logger"

	"gotail.org/core/page"
	"gotail.org/internal/instead"
	"gotail.org/internal/testutil"
)

// sqlCapture is a GORM logger that records the statements it sees.
type sqlCapture struct {
	mu  sync.Mutex
	sql []string
}

func (c *sqlCapture) LogMode(logger.LogLevel) logger.Interface      { return c }
func (c *sqlCapture) Info(context.Context, string, ...interface{})  {}
func (c *sqlCapture) Warn(context.Context, string, ...interface{})  {}
func (c *sqlCapture) Error(context.Context, string, ...interface{}) {}

func (c *sqlCapture) Trace(_ context.Context, _ time.Time, fc func() (string, int64), _ error) {
	sql, _ := fc()
	c.mu.Lock()
	c.sql = append(c.sql, sql)
	c.mu.Unlock()
}

func (c *sqlCapture) reset() {
	c.mu.Lock()
	c.sql = nil
	c.mu.Unlock()
}

func (c *sqlCapture) only(t *testing.T) string {
	t.Helper()
	c.mu.Lock()
	defer c.mu.Unlock()
	if len(c.sql) != 1 {
		t.Fatalf("%d statements, want 1: %v", len(c.sql), c.sql)
	}
	return c.sql[0]
}

func (c *sqlCapture) statements() []string {
	c.mu.Lock()
	defer c.mu.Unlock()
	return append([]string(nil), c.sql...)
}

// TestTreeRewritesAreOneStatementEach: a rename or move must take the same number of
// writes whatever the size of the subtree.
func TestTreeRewritesAreOneStatementEach(t *testing.T) {
	s, root := newTestStore(t)
	ctx := context.Background()

	mk := func(parent *page.BasePage, slug string) *SectionPage {
		p := &SectionPage{}
		p.BasePage.Title = slug
		p.BasePage.Slug = slug
		if err := s.CreatePage(ctx, parent, p); err != nil {
			t.Fatal(err)
		}
		return p
	}
	// subtree makes a page with children children, each with one of its own.
	subtree := func(slug string, children int) *SectionPage {
		top := mk(root, slug)
		for i := 0; i < children; i++ {
			kid := mk(top.GetBasePage(), slug+"-kid-"+strconv.Itoa(i))
			mk(kid.GetBasePage(), slug+"-leaf-"+strconv.Itoa(i))
		}
		return top
	}

	// writes counts the UPDATE statements that fn runs.
	writes := func(fn func() error) int {
		t.Helper()
		cap := &sqlCapture{}
		prev := s.DB().Logger
		s.DB().Logger = cap
		defer func() { s.DB().Logger = prev }()
		if err := fn(); err != nil {
			t.Fatal(err)
		}
		n := 0
		for _, sql := range cap.statements() {
			if strings.HasPrefix(strings.ToUpper(strings.TrimSpace(sql)), "UPDATE") {
				n++
			}
		}
		return n
	}

	small := subtree("small", 1)  // 3 pages
	large := subtree("large", 10) // 21 pages
	dest := mk(root, "dest")

	small.BasePage.Slug = "small-renamed"
	smallRename := writes(func() error { return s.SavePage(ctx, small) })
	large.BasePage.Slug = "large-renamed"
	largeRename := writes(func() error { return s.SavePage(ctx, large) })
	if smallRename != largeRename {
		t.Errorf("renaming 3 pages took %d writes, renaming 21 took %d", smallRename, largeRename)
	}

	smallMove := writes(func() error { return s.MovePage(ctx, small.GetBasePage(), dest.GetBasePage()) })
	largeMove := writes(func() error { return s.MovePage(ctx, large.GetBasePage(), dest.GetBasePage()) })
	if smallMove != largeMove {
		t.Errorf("moving 3 pages took %d writes, moving 21 took %d", smallMove, largeMove)
	}

	for i := 0; i < 12; i++ {
		mk(dest.GetBasePage(), "sibling-"+strconv.Itoa(i))
	}
	oneKid := mk(root, "one-kid")
	mk(oneKid.GetBasePage(), "only-child")
	manyKids := mk(root, "many-kids")
	for i := 0; i < 15; i++ {
		mk(manyKids.GetBasePage(), "kid-"+strconv.Itoa(i))
	}
	smallReorder := writes(func() error { return s.ReorderPage(ctx, oneKid.GetBasePage(), 0) })
	largeReorder := writes(func() error { return s.ReorderPage(ctx, manyKids.GetBasePage(), 0) })
	if smallReorder != largeReorder {
		t.Errorf("reordering with 1 sibling took %d writes, with 15 took %d", smallReorder, largeReorder)
	}

	var moved page.BasePage
	if err := s.DB().Where("slug = ?", "large-renamed").First(&moved).Error; err != nil {
		t.Fatal(err)
	}
	if moved.Path != "root.dest.large-renamed" {
		t.Errorf("moved page path = %q", moved.Path)
	}
	if moved.Depth != 2 {
		t.Errorf("moved page depth = %d, want 2", moved.Depth)
	}
	var child page.BasePage
	if err := s.DB().Where("slug = ?", "large-kid-3").First(&child).Error; err != nil {
		t.Fatal(err)
	}
	if child.Path != "root.dest.large-renamed.large-kid-3" {
		t.Errorf("moved child path = %q", child.Path)
	}
	if child.Depth != 3 {
		t.Errorf("moved child depth = %d, want 3", child.Depth)
	}
	var leaf page.BasePage
	if err := s.DB().Where("slug = ?", "large-leaf-3").First(&leaf).Error; err != nil {
		t.Fatal(err)
	}
	if string(leaf.Path) != "root.dest.large-renamed.large-kid-3.large-leaf-3" || leaf.Depth != 4 {
		t.Errorf("moved grandchild path = %q depth = %d", leaf.Path, leaf.Depth)
	}
}

func explain(t *testing.T, db *gorm.DB, sql string) string {
	t.Helper()
	var rows []struct {
		Detail string // SQLite
		Plan   string `gorm:"column:QUERY PLAN"` // PostgreSQL
	}
	err := db.Transaction(func(tx *gorm.DB) error {
		if tx.Dialector.Name() == "postgres" {
			tx.Exec("SET LOCAL enable_seqscan = off") // or it reads so small a table whole
			return tx.Raw("EXPLAIN " + sql).Scan(&rows).Error
		}
		return tx.Raw("EXPLAIN QUERY PLAN " + sql).Scan(&rows).Error
	})
	if err != nil {
		t.Fatalf("explaining %s: %v", sql, err)
	}
	details := make([]string, 0, len(rows))
	for _, r := range rows {
		details = append(details, r.Detail+r.Plan)
	}
	return strings.Join(details, "; ")
}

// TestTreeRangeCoversEverySlug reads slugs that sort near both ends of the range.
func TestTreeRangeCoversEverySlug(t *testing.T) {
	s, root := newTestStore(t)
	ctx := context.Background()

	mk := func(parent *page.BasePage, slug string) *SectionPage {
		p := &SectionPage{}
		p.BasePage.Title = slug
		p.BasePage.Slug = slug
		if err := s.CreatePage(ctx, parent, p); err != nil {
			t.Fatal(err)
		}
		return p
	}

	home := mk(root, "home")
	slugs := []string{"0zero", "9nine", "a", "z", "z-z", "z_z", "m-1"}
	for _, slug := range slugs {
		mk(home.GetBasePage(), slug)
	}
	deep := mk(home.GetBasePage(), "deep")
	mk(deep.GetBasePage(), "under")
	neighbour := mk(root, "neighbour") // same level, must stay out of home's subtree

	kids, err := s.GetChildren(ctx, home.GetBasePage())
	if err != nil {
		t.Fatal(err)
	}
	if len(kids) != len(slugs)+1 {
		t.Errorf("children = %d (%v), want %d", len(kids), slugsOf(kids), len(slugs)+1)
	}

	desc, err := s.GetDescendants(ctx, home.GetBasePage())
	if err != nil {
		t.Fatal(err)
	}
	if len(desc) != len(slugs)+2 {
		t.Errorf("descendants = %d (%v), want %d", len(desc), slugsOf(desc), len(slugs)+2)
	}

	for _, p := range append(kids, desc...) {
		if p.Path == neighbour.Path {
			t.Fatalf("the range reached a sibling: %q", p.Path)
		}
	}
}

func slugsOf(pages []page.BasePage) []string {
	out := make([]string, 0, len(pages))
	for i := range pages {
		out = append(out, pages[i].Slug)
	}
	return out
}

func TestSubtreeReadIsIndexed(t *testing.T) {
	registerTestTypes(t)
	ctx := context.Background()
	db := testutil.NewTestDB(t, &page.BasePage{}, &page.Site{})
	if err := page.MigrateExtras(db); err != nil {
		t.Fatal(err)
	}
	s := page.NewStore(db)
	root, err := s.EnsureAbstractRoot(ctx)
	if err != nil {
		t.Fatal(err)
	}
	home := &SectionPage{}
	home.BasePage.Title, home.BasePage.Slug = "Home", "home"
	if err := s.CreatePage(ctx, root, home); err != nil {
		t.Fatal(err)
	}
	for i, slug := range []string{"a", "b", "c"} {
		p := &SectionPage{}
		p.BasePage.Title, p.BasePage.Slug, p.BasePage.SortOrder = slug, slug, i
		if err := s.CreatePage(ctx, home.GetBasePage(), p); err != nil {
			t.Fatal(err)
		}
	}

	if _, err := s.GetPage(ctx, root.ID); err != nil { // reads the sites, once
		t.Fatal(err)
	}
	cap := &sqlCapture{}
	db.Logger = cap

	cap.reset()
	if _, err := s.GetChildren(ctx, home.GetBasePage()); err != nil {
		t.Fatal(err)
	}
	plan := explain(t, db, cap.only(t))
	if !strings.Contains(plan, "idx_gotail_pages_level") && db.Dialector.Name() == "sqlite" { // PostgreSQL knows that there are only five pages
		t.Errorf("the children are not read from the index of their level: %s", plan)
	}

	cap.reset()
	if _, err := s.GetDescendants(ctx, home.GetBasePage()); err != nil {
		t.Fatal(err)
	}
	plan = explain(t, db, cap.only(t))
	if !strings.Contains(plan, "idx_gotail_pages_path") {
		t.Errorf("descendants read is not a range on the path index: %s", plan)
	}
}

func TestGetPagesTakesAnyNumberOfIDs(t *testing.T) {
	registerTestTypes(t)
	db := testutil.NewTestDB(t, &page.BasePage{})
	last := page.BasePage{Title: "Last", Slug: "last", Path: "last", ContentType: "section.SectionPage"}
	last.ID = 40000
	if err := instead.Own(db).Create(&last).Error; err != nil {
		t.Fatal(err)
	}
	ids := make([]uint, 40000)
	for i := range ids {
		ids[i] = uint(i + 1)
	}
	pages, err := page.NewStore(db).GetPages(context.Background(), ids)
	if err != nil || len(pages) != 1 || pages[40000].Title != "Last" {
		t.Errorf("GetPages = %v, %v", pages, err)
	}
}
