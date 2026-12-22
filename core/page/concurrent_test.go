package page_test

import (
	"context"
	"fmt"
	"sync"
	"testing"

	"github.com/gotailhq/gotail/core/page"
)

func TestEditorsWorkingAtTheSameMoment(t *testing.T) {
	s, root := newTestStore(t)
	ctx := context.Background()
	archive := &SectionPage{}
	archive.Title, archive.Slug = "Archive", "archive"
	if err := s.CreatePage(ctx, root, archive); err != nil {
		t.Fatal(err)
	}

	steps := []struct {
		name string
		do   func(p *SectionPage) error
	}{
		{"create", func(p *SectionPage) error { return s.CreatePage(ctx, root, p) }},
		{"publish", func(p *SectionPage) error { return s.Publish(ctx, p) }},
		{"save a draft", func(p *SectionPage) error { p.Title = "Changed"; return s.SavePage(ctx, p) }},
		{"rename", func(p *SectionPage) error { p.Slug += "-new"; return s.Publish(ctx, p) }},
		{"reorder", func(p *SectionPage) error { return s.ReorderPage(ctx, p.GetBasePage(), 0) }},
		{"move", func(p *SectionPage) error { return s.MovePage(ctx, p.GetBasePage(), archive.GetBasePage()) }},
		{"delete", func(p *SectionPage) error {
			if p.Slug == "page-0-new" {
				return nil // one stays, to be counted below
			}
			return s.DeletePage(ctx, p.GetBasePage(), false)
		}},
	}
	var wg sync.WaitGroup
	for i := range 6 {
		wg.Go(func() {
			p := &SectionPage{}
			p.Title, p.Slug = "Page", fmt.Sprint("page-", i)
			for _, step := range steps {
				if err := step.do(p); err != nil {
					t.Errorf("editor %d, %s: %v", i, step.name, err)
					return
				}
			}
		})
	}
	wg.Wait()

	for _, parent := range []*page.BasePage{root, archive.GetBasePage()} {
		stored, err := s.GetPage(ctx, parent.ID)
		if err != nil {
			t.Fatal(err)
		}
		children, err := s.GetChildren(ctx, stored)
		if err != nil {
			t.Fatal(err)
		}
		if len(children) != 1 || stored.NumChild != 1 {
			t.Errorf("%s has %d pages and counts %d, want 1", stored.Title, len(children), stored.NumChild)
		}
	}
}
