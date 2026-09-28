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

	"github.com/gotailhq/gotail/core/page"
	"github.com/gotailhq/gotail/internal/testutil"
)

// sqlCapture records the statements a query issued, so a test can ask the
// database to explain the SQL the tree reads really use.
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

// TestTreeRewritesAreOneStatementEach pins the batching: what a save, a rename, a
// move or a reorder costs is the same however many rows are below the page.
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

	// writes runs fn and counts the statements that wrote.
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

	small := subtree("small", 1)  // 3 pages below the root's child
	large := subtree("large", 10) // 21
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
	// Reordering writes every sibling a place, so this is where one statement in
	// place of one per sibling shows.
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

	// The writes still left the tree consistent: a rename does not change slugs,
	// only the paths below the page.
	var moved page.BasePage
	if err := s.DB().Where("slug = ?", "large-renamed").First(&moved).Error; err != nil {
		t.Fatal(err)
	}
	if string(moved.Path) != "root.dest.large-renamed" || string(moved.URLPath) != "root.dest.large-renamed" {
		t.Errorf("moved page path = %q url = %q", moved.Path, moved.URLPath)
	}
	if moved.Depth != 2 {
		t.Errorf("moved page depth = %d, want 2", moved.Depth)
	}
	var child page.BasePage
	if err := s.DB().Where("slug = ?", "large-kid-3").First(&child).Error; err != nil {
		t.Fatal(err)
	}
	if string(child.Path) != "root.dest.large-renamed.large-kid-3" || string(child.URLPath) != string(child.Path) {
		t.Errorf("moved child path = %q url = %q", child.Path, child.URLPath)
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

// explain returns the query plan of a statement.
func explain(t *testing.T, db *gorm.DB, sql string) string {
	t.Helper()
	var rows []struct{ Detail string }
	if err := db.Raw("EXPLAIN QUERY PLAN " + sql).Scan(&rows).Error; err != nil {
		t.Fatalf("explaining %s: %v", sql, err)
	}
	details := make([]string, 0, len(rows))
	for _, r := range rows {
		details = append(details, r.Detail)
	}
	return strings.Join(details, "; ")
}

// TestTreeRangeCoversEverySlug reads a subtree whose slugs sit on the edges of
// the range: digits, hyphens and underscores sort above "/", which a prefix
// bound of "x./" would leave out.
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

	// A sibling sorting either side of the bound is not in the range.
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

// TestSubtreeReadIsIndexed pins the plan: a subtree read is a range on the path
// index, not a scan of the page table. An index on deleted_at — which the model
// used to declare — is what made the planner choose the scan instead, so this
// fails if one comes back.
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

	cap := &sqlCapture{}
	db.Logger = cap

	cap.reset()
	if _, err := s.GetChildren(ctx, home.GetBasePage()); err != nil {
		t.Fatal(err)
	}
	plan := explain(t, db, cap.only(t))
	if !strings.Contains(plan, "idx_pages_path") {
		t.Errorf("children read is not a range on the path index: %s", plan)
	}

	cap.reset()
	if _, err := s.GetDescendants(ctx, home.GetBasePage()); err != nil {
		t.Fatal(err)
	}
	plan = explain(t, db, cap.only(t))
	if !strings.Contains(plan, "idx_pages_path") {
		t.Errorf("descendants read is not a range on the path index: %s", plan)
	}
}
