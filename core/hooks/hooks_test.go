package hooks_test

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"gotail.org/core/hooks"
	"gotail.org/core/media"
	"gotail.org/core/page"
	"gotail.org/core/snippet"
	"gotail.org/internal/logs"
)

type articlePage struct {
	page.BasePage `gorm:"embedded"`
	Summary       string `json:"summary"`
}

func (articlePage) ContentType() string          { return "hooks.ArticlePage" }
func (articlePage) TemplatePath() string         { return "" }
func (articlePage) AllowedParentTypes() []string { return nil }
func (articlePage) AllowedChildTypes() []string  { return nil }

type authorSnippet struct {
	ID   uint   `json:"id"`
	Name string `json:"name"`
}

func (authorSnippet) TableName() string                { return "hooks_authors" }
func (authorSnippet) DisplayName() string              { return "Authors" }
func (authorSnippet) ListFields() []string             { return []string{"Name"} }
func (authorSnippet) SearchFields() []string           { return nil }
func (authorSnippet) EditFields() []snippet.FieldGroup { return nil }
func (authorSnippet) Meta() snippet.SnippetMeta        { return snippet.SnippetMeta{} }
func (authorSnippet) Defaults() map[string]any         { return nil }

func TestPageHooksAreNarrowed(t *testing.T) {
	defer hooks.Reset()
	ctx := context.Background()

	var typed, anyPage []string
	// Typed to one page type, so it hears about that type and no other.
	hooks.AfterPublish(func(ctx context.Context, p *articlePage) error {
		typed = append(typed, p.BasePage.Title)
		return nil
	})
	// The base page, narrowed by the models named after it.
	hooks.AfterPublish(func(ctx context.Context, p *page.BasePage) error {
		anyPage = append(anyPage, p.Title)
		return nil
	}, &articlePage{})

	article := &articlePage{}
	article.BasePage.Title = "Article"
	other := &otherPage{}
	other.BasePage.Title = "Other"

	if err := hooks.Fire(ctx, hooks.HookAfterPublish, other); err != nil {
		t.Fatalf("Fire: %v", err)
	}
	if len(typed) != 0 || len(anyPage) != 0 {
		t.Errorf("a page of another type reached the handlers: %v %v", typed, anyPage)
	}

	if err := hooks.Fire(ctx, hooks.HookAfterPublish, article); err != nil {
		t.Fatalf("Fire: %v", err)
	}
	if len(typed) != 1 || typed[0] != "Article" {
		t.Errorf("typed handler got %v", typed)
	}
	if len(anyPage) != 1 || anyPage[0] != "Article" {
		t.Errorf("model-narrowed handler got %v", anyPage)
	}
}

func TestSavingRefusesAndPublishingReports(t *testing.T) {
	defer hooks.Reset()
	ctx := context.Background()
	p := &articlePage{}
	p.BasePage.Title = "Article"

	hooks.BeforeSave(func(ctx context.Context, p *articlePage) error {
		return errors.New("no summary")
	})
	if err := hooks.Fire(ctx, hooks.HookBeforeSave, p); err == nil {
		t.Error("a refusing BeforeSave hook must return its error")
	}

	hooks.AfterPublish(func(ctx context.Context, p *articlePage) error {
		return errors.New("webhook down")
	})
	if err := hooks.Fire(ctx, hooks.HookAfterPublish, p); err != nil {
		t.Errorf("an error from AfterPublish must not fail the publish: %v", err)
	}
}

func TestAHandlerThatPanicsStopsNoOther(t *testing.T) {
	defer hooks.Reset()
	ctx := context.Background()
	heard := 0
	hooks.AfterPublish(func(ctx context.Context, p *articlePage) error {
		var author *authorSnippet
		return errors.New(author.Name)
	})
	hooks.AfterPublish(func(ctx context.Context, p *articlePage) error { heard++; return nil })
	if err := hooks.Fire(ctx, hooks.HookAfterPublish, &articlePage{}); err != nil || heard != 1 {
		t.Errorf("the next handler was called %d times, and the publish got %v", heard, err)
	}

	hooks.BeforeSave(func(ctx context.Context, p *articlePage) error { panic("no summary") })
	err := hooks.Fire(ctx, hooks.HookBeforeSave, &articlePage{})
	var refusal *hooks.Refusal
	if err == nil || errors.As(err, &refusal) || !strings.Contains(err.Error(), "hooks_test.go") {
		t.Errorf("a broken BeforeSave gives %v, want an error for the log that says where it is", err)
	}
}

// A handler may save the very page that it was called for, with any handle and any context.
func TestAHandlerIsNotCalledAgainForWhatItIsWorkingOn(t *testing.T) {
	defer hooks.Reset()
	var calls []string
	save := func(p *articlePage) error { return hooks.Fire(context.Background(), hooks.HookAfterSave, p) }
	again := func(p *articlePage) *articlePage { // as GORM reads it, or as a copy
		q := *p
		return &q
	}
	one, two := &articlePage{}, &articlePage{}
	one.ID, two.ID = 1, 2
	hooks.AfterSave(func(_ context.Context, p *articlePage) error {
		calls = append(calls, fmt.Sprint("first ", p.ID))
		return save(again(p))
	})
	hooks.AfterSave(func(_ context.Context, p *articlePage) error {
		calls = append(calls, fmt.Sprint("second ", p.ID))
		return nil
	})
	if err := save(one); err != nil || !slices.Equal(calls, []string{"first 1", "second 1", "second 1"}) { // the other one hears of both
		t.Errorf("%v, and the calls are %q", err, calls)
	}

	// Two pages that save each other.
	calls = nil
	hooks.Reset()
	hooks.AfterSave(func(_ context.Context, p *articlePage) error {
		calls = append(calls, fmt.Sprint(p.ID))
		if p.ID == 1 {
			return save(again(two))
		}
		return save(again(one))
	})
	if err := save(one); err != nil || !slices.Equal(calls, []string{"1", "2"}) {
		t.Errorf("%v, and the calls are for %q", err, calls)
	}

	// The next save is another one.
	calls = nil
	hooks.Reset()
	hooks.AfterSave(func(_ context.Context, p *articlePage) error { calls = append(calls, "called"); return save(p) })
	for _, p := range []*articlePage{one, one, {}} {
		if err := save(p); err != nil {
			t.Fatal(err)
		}
	}
	if len(calls) != 3 {
		t.Errorf("three saves have called it %d times", len(calls))
	}
}

// What somebody else does at the same moment is no part of it.
func TestAHandlerHearsOfWhatOthersDoMeanwhile(t *testing.T) {
	defer hooks.Reset()
	var calls atomic.Int64
	both := make(chan struct{})
	hooks.AfterSave(func(context.Context, *articlePage) error {
		if calls.Add(1) == 2 {
			close(both)
		}
		select {
		case <-both:
			return nil
		case <-time.After(5 * time.Second):
			return errors.New("nobody else came")
		}
	})
	page := articlePage{}
	page.ID = 7
	var all sync.WaitGroup
	for range 2 {
		all.Go(func() { _ = hooks.Fire(context.Background(), hooks.HookAfterSave, &page) })
	}
	all.Wait()
	if calls.Load() != 2 {
		t.Errorf("two saves at once have called it %d times", calls.Load())
	}
}

// A handler that makes something new every time would never end, and the program would grow until it stops.
func TestAHandlerThatNeverEndsIsLeftOutAtSomeTime(t *testing.T) {
	defer hooks.Reset()
	defer logs.UseDefault(nil)
	var log bytes.Buffer
	logs.UseDefault(slog.New(slog.NewTextHandler(&log, nil)))
	calls := 0
	hooks.AfterSave(func(context.Context, *articlePage) error {
		calls++
		next := &articlePage{}
		next.ID = uint(calls)
		return hooks.Fire(context.Background(), hooks.HookAfterSave, next)
	})
	if err := hooks.Fire(context.Background(), hooks.HookAfterSave, &articlePage{}); err != nil || calls != 1000 {
		t.Errorf("%d calls, %v", calls, err)
	}
	if got := log.String(); strings.Count(got, "\n") != 1 || !strings.Contains(got, "left out after 1000 times") || !strings.Contains(got, "*hooks_test.articlePage") {
		t.Errorf("the log says %q", got)
	}
	hooks.BeforeSave(func(context.Context, *articlePage) error {
		return hooks.Fire(context.Background(), hooks.HookBeforeSave, &articlePage{})
	})
	if err := hooks.Fire(context.Background(), hooks.HookBeforeSave, &articlePage{}); err == nil {
		t.Error("a BeforeSave without an end lets everything pass")
	}
}

func BenchmarkFire(b *testing.B) {
	defer hooks.Reset()
	hooks.AfterSave(func(context.Context, *articlePage) error { return nil })
	page := &articlePage{}
	page.ID = 7
	for b.Loop() {
		_ = hooks.Fire(context.Background(), hooks.HookAfterSave, page)
	}
}

func TestWhoWantsTheWholeModel(t *testing.T) {
	article := &articlePage{}
	for _, tc := range []struct {
		name     string
		register func()
		want     bool
	}{
		{"nobody", func() {}, false},
		{"any page", func() { hooks.AfterDelete(func(context.Context, *page.BasePage) error { return nil }) }, false},
		{"another type", func() { hooks.AfterDelete(func(context.Context, *otherPage) error { return nil }) }, false},
		{"another event", func() { hooks.AfterSave(func(context.Context, *articlePage) error { return nil }) }, false},
		{"this type", func() { hooks.AfterDelete(func(context.Context, *articlePage) error { return nil }) }, true},
		{"anything", func() { hooks.AfterDelete(func(context.Context, any) error { return nil }) }, true},
		{"anything of another type", func() { hooks.AfterDelete(func(context.Context, any) error { return nil }, &otherPage{}) }, false},
	} {
		hooks.Reset()
		tc.register()
		if got := hooks.Wants(hooks.HookAfterDelete, article); got != tc.want {
			t.Errorf("%s: %v, want %v", tc.name, got, tc.want)
		}
	}
	hooks.Reset()
}

func TestSnippetHooksAreNarrowedByTable(t *testing.T) {
	defer hooks.Reset()
	ctx := context.Background()

	var heard []string
	hooks.AfterSave(func(ctx context.Context, s *authorSnippet) error {
		heard = append(heard, s.Name)
		return nil
	})

	if err := hooks.Fire(ctx, hooks.HookAfterSave, &authorSnippet{Name: "Ada"}); err != nil {
		t.Fatalf("Fire: %v", err)
	}
	if err := hooks.Fire(ctx, hooks.HookAfterSave, &otherSnippet{}); err != nil {
		t.Fatalf("Fire: %v", err)
	}
	if len(heard) != 1 || heard[0] != "Ada" {
		t.Errorf("handlers heard %v, want just the author", heard)
	}
}

func TestNamingModelsOfAnotherKindIsRefused(t *testing.T) {
	defer hooks.Reset()

	refuses := func(what string, register func()) {
		t.Helper()
		defer func() {
			r := recover()
			if r == nil {
				t.Fatalf("naming %s was accepted", what)
			}
			t.Logf("refused: %v", r)
		}()
		register()
	}

	refuses("a snippet to a page-typed handler", func() {
		hooks.AfterSave(func(ctx context.Context, p *articlePage) error { return nil },
			&articlePage{}, &authorSnippet{})
	})
	refuses("a page to a snippet-typed handler", func() {
		hooks.AfterSave(func(ctx context.Context, s *authorSnippet) error { return nil },
			&articlePage{}, &authorSnippet{})
	})
}

// TestNamingModelsOfAnyKindIsAllowed: a handler taking any hears every model it names.
func TestNamingModelsOfAnyKindIsAllowed(t *testing.T) {
	defer hooks.Reset()
	ctx := context.Background()

	var heard []string
	hooks.AfterSave(func(ctx context.Context, m any) error {
		heard = append(heard, fmt.Sprintf("%T", m))
		return nil
	}, &articlePage{}, &authorSnippet{})

	if err := hooks.Fire(ctx, hooks.HookAfterSave, &articlePage{}); err != nil {
		t.Fatalf("Fire page: %v", err)
	}
	if err := hooks.Fire(ctx, hooks.HookAfterSave, &authorSnippet{Name: "Ada"}); err != nil {
		t.Fatalf("Fire snippet: %v", err)
	}
	if err := hooks.Fire(ctx, hooks.HookAfterSave, &otherSnippet{}); err != nil {
		t.Fatalf("Fire other snippet: %v", err)
	}

	want := []string{"*hooks_test.articlePage", "*hooks_test.authorSnippet"}
	if len(heard) != len(want) || heard[0] != want[0] || heard[1] != want[1] {
		t.Errorf("an any-typed handler naming both kinds heard %v, want %v", heard, want)
	}
}

// TestRegistrationAfterResetHears: Reset has to clear the typed handlers too, or the
// next registration is never called.
func TestRegistrationAfterResetHears(t *testing.T) {
	defer hooks.Reset()
	ctx := context.Background()

	hooks.AfterSave(func(ctx context.Context, p *articlePage) error { return nil })
	hooks.Reset()

	var heard int
	hooks.AfterSave(func(ctx context.Context, p *articlePage) error {
		heard++
		return nil
	})
	if err := hooks.Fire(ctx, hooks.HookAfterSave, &articlePage{}); err != nil {
		t.Fatalf("Fire: %v", err)
	}
	if heard != 1 {
		t.Errorf("the handler registered after Reset heard %d events, want 1", heard)
	}
}

// otherPage and otherSnippet are here to be *not* the types above.
type otherPage struct {
	page.BasePage `gorm:"embedded"`
}

func (otherPage) ContentType() string          { return "hooks.OtherPage" }
func (otherPage) TemplatePath() string         { return "" }
func (otherPage) AllowedParentTypes() []string { return nil }
func (otherPage) AllowedChildTypes() []string  { return nil }

type otherSnippet struct {
	ID uint `json:"id"`
}

func (otherSnippet) TableName() string                { return "hooks_others" }
func (otherSnippet) DisplayName() string              { return "Others" }
func (otherSnippet) ListFields() []string             { return nil }
func (otherSnippet) SearchFields() []string           { return nil }
func (otherSnippet) EditFields() []snippet.FieldGroup { return nil }
func (otherSnippet) Meta() snippet.SnippetMeta        { return snippet.SnippetMeta{} }
func (otherSnippet) Defaults() map[string]any         { return nil }

type credited struct {
	media.Image `gorm:"embedded"`
	Credit      string
}

func (credited) TableName() string { return "photos" }

func TestAHandlerForAnImageGetsThatOfAnOwnModel(t *testing.T) {
	defer hooks.Reset()
	var heard []string
	hear := func(what string) func(context.Context, *media.Image) error {
		return func(_ context.Context, img *media.Image) error {
			heard = append(heard, what+" "+img.Title)
			img.Title += "!"
			return nil
		}
	}
	hooks.BeforeSave(hear("any image"))
	hooks.BeforeSave(hear("a photo"), &credited{})
	photo := &credited{Image: media.Image{Title: "Quay"}}
	for _, model := range []any{photo, &media.Image{Title: "Ferry"}, &media.Document{Title: "Plan"}} {
		if err := hooks.Fire(t.Context(), hooks.HookBeforeSave, model); err != nil {
			t.Fatal(err)
		}
	}
	if got := strings.Join(heard, ", "); got != "any image Quay, a photo Quay!, any image Ferry" || photo.Title != "Quay!!" {
		t.Errorf("the handlers heard %s, and the title is %s", got, photo.Title)
	}
}

type product struct{ Name string }

func (product) TableName() string { return "products" }

type variant struct{ Of *product }

func (variant) TableName() string      { return "variants" }
func (v *variant) Base() *product      { return v.Of }
func (v *variant) GetBasePage() string { return v.Of.Name }

func TestAMethodThatIsCalledBaseCanMeanAnythingElse(t *testing.T) {
	defer hooks.Reset()
	hooks.BeforeSave(func(_ context.Context, p *product) error { return errors.New("nobody has saved a product") })
	for _, model := range []*variant{{Of: &product{"Rope"}}, {}} {
		if err := hooks.Fire(t.Context(), hooks.HookBeforeSave, model); err != nil {
			t.Error(err)
		}
	}
}

// GoTail passes a pointer, so it would never be called.
func TestAHandlerThatTakesAModelByValueIsRefused(t *testing.T) {
	defer hooks.Reset()
	for name, register := range map[string]func(){
		"*hooks_test.articlePage": func() { hooks.BeforeSave(func(context.Context, articlePage) error { return nil }) },
		"*page.BasePage":          func() { hooks.AfterPublish(func(context.Context, page.BasePage) error { return nil }) },
	} {
		func() {
			defer func() {
				if said := fmt.Sprint(recover()); !strings.Contains(said, name) {
					t.Errorf("it says %s, and not that it has to be a %s", said, name)
				}
			}()
			register()
		}()
	}
}
