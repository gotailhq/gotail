package page_test

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"gorm.io/gorm"

	"gotail.org/core/hooks"
	"gotail.org/core/page"
	"gotail.org/core/versioning"
)

func TestWhatIsStoredAlongWithAPage(t *testing.T) {
	s, root := newTestStore(t)
	ctx, db := context.Background(), s.DB()
	hooks.Reset()
	defer hooks.Reset()
	entries := func() (n int64) {
		if err := db.Model(&versioning.Revision{}).Count(&n).Error; err != nil {
			t.Fatal(err)
		}
		return n
	}
	var heard, seen []string
	hear := func(_ context.Context, p *page.BasePage) error {
		heard = append(heard, fmt.Sprintf("%d entries", entries())) // from outside, where only what is stored for good can be seen
		return nil
	}
	hooks.AfterSave(hear)
	hooks.AfterPublish(hear)
	hooks.AfterUnpublish(hear)

	var problem error
	along := s.Also(func(tx *gorm.DB, p page.PageInterface) error {
		base := p.GetBasePage()
		seen = append(seen, fmt.Sprintf("%s, live %v, draft %v", p.(*SectionPage).Intro, base.Live, base.HasUnpublishedChanges))
		entry := versioning.Revision{ContentType: base.ContentType, ObjectID: base.ID, Data: versioning.Snapshot("{}"), CreatedAt: time.Now()}
		return errors.Join(tx.Create(&entry).Error, problem)
	})
	p := newSection("news")
	save := func(intro string) func() error {
		return func() error { p.Intro = intro; return along.SavePage(ctx, p) }
	}
	for i, step := range []struct {
		name string
		do   func() error
		want string
	}{
		{"create", func() error { p.ID = 0; return along.CreatePage(ctx, root, p) }, "intro of news, live false, draft false"},
		{"save", save("first"), "first, live false, draft false"},
		{"publish", func() error { return along.Publish(ctx, p) }, "first, live true, draft false"},
		{"save a draft", save("second"), "second, live true, draft true"},
		{"discard it", func() error { return along.DiscardDraft(ctx, p, 1) }, "first, live true, draft false"},
		{"save another draft", save("third"), "third, live true, draft true"},
		{"unpublish", func() error { return along.Unpublish(ctx, p) }, "third, live false, draft false"},
		{"publish again", func() error { return along.Publish(ctx, p) }, "third, live true, draft false"},
	} {
		before := everything(t, db)
		heard, seen, problem = nil, nil, errors.New("the disk is full")
		if err := step.do(); !errors.Is(err, problem) || heard != nil || entries() != int64(i) || everything(t, db) != before {
			t.Errorf("%s: %v, signals %v, %d entries, and the tables are\n%s", step.name, err, heard, entries(), everything(t, db))
		}
		heard, seen, problem = nil, nil, nil
		if err := step.do(); err != nil {
			t.Fatal(step.name, err)
		}
		if got := strings.Join(seen, "; "); got != step.want {
			t.Errorf("%s: it gets %q, want %q", step.name, got, step.want)
		}
		if want := fmt.Sprintf("%d entries", i+1); len(heard) != 1 || heard[0] != want {
			t.Errorf("%s: the signals find %v, want %s", step.name, heard, want)
		}
	}
}
