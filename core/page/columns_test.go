package page_test

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"

	"gotail.org/core/page"
)

// A draft has no PublishedAt, a planned page has one that is still to come, and any other says since when the page is online.
func TestPublishedAtSaysWhetherAPageIsOnline(t *testing.T) {
	s, root := newTestStore(t)
	ctx := context.Background()
	p := &SectionPage{}
	p.Title, p.Slug = "Harbour", "harbour"
	step := func(what string, err error, live bool, at *time.Time) {
		t.Helper()
		if err != nil {
			t.Fatal(what, err)
		}
		stored, err := s.GetPage(ctx, p.ID)
		if err != nil {
			t.Fatal(err)
		}
		for who, base := range map[string]*page.BasePage{"stored": stored, "in the hands of the caller": &p.BasePage} {
			if base.Live != live || (base.PublishedAt == nil) != (at == nil) || at != nil && base.PublishedAt.Sub(*at).Abs() > 5*time.Second {
				t.Errorf("%s, %s: live %v since %v, want %v since %v", what, who, base.Live, base.PublishedAt, live, at)
			}
		}
	}
	now, tomorrow := time.Now(), time.Now().Add(24*time.Hour)
	step("created", s.CreatePage(ctx, root, p), false, nil)
	step("planned", s.SchedulePublish(ctx, p, tomorrow, 0), false, &tomorrow)
	step("saved, which cancels the plan", s.SavePage(ctx, p), false, nil)
	step("planned again", s.SchedulePublish(ctx, p, tomorrow, 0), false, &tomorrow)
	step("cancelled", s.CancelSchedule(ctx, p), false, nil)
	step("planned once more", s.SchedulePublish(ctx, p, tomorrow, 0), false, &tomorrow)
	step("published before that", s.Publish(ctx, p), true, &now)

	longAgo := now.AddDate(-6, 0, 0)
	if err := s.DB().Exec("UPDATE gotail_pages SET published_at = ?, first_published_at = ? WHERE id = ?", longAgo, longAgo, p.ID).Error; err != nil {
		t.Fatal(err)
	}
	p.Title = "The harbour"
	step("changed", s.Publish(ctx, p), true, &longAgo)
	p.Title = "Our harbour"
	step("with a draft", s.SavePage(ctx, p), true, &longAgo)
	step("with a draft that is planned", s.SchedulePublish(ctx, p, tomorrow, 0), true, &longAgo)
	step("offline", s.Unpublish(ctx, p), false, nil)
	step("online again, with the old date", s.Publish(ctx, p), true, &longAgo)
	step("offline again", s.Unpublish(ctx, p), false, nil)
	step("planned again", s.SchedulePublish(ctx, p, tomorrow, 0), false, &tomorrow)
	due, err := s.NextSchedules(ctx, 1)
	if err != nil || len(due) != 1 {
		t.Fatal(due, err)
	}
	_, err = s.FailSchedule(ctx, due[0], "The database is on holiday.")
	p.PublishedAt = nil // nobody has p in hand then
	step("failed", err, false, nil)
}

func TestAPlannedPageIsOnlineSinceTheTimeThatWasSet(t *testing.T) {
	s, root := newTestStore(t)
	ctx := context.Background()
	p := &SectionPage{}
	p.Title, p.Slug = "Harbour", "harbour"
	if err := errors.Join(s.CreatePage(ctx, root, p), s.SchedulePublish(ctx, p, time.Now().Add(time.Hour), 0)); err != nil {
		t.Fatal(err)
	}
	set := time.Now().Add(-time.Minute).Truncate(time.Second)
	if err := s.DB().Exec("UPDATE gotail_page_schedules SET at = ?", set.UTC()).Error; err != nil {
		t.Fatal(err)
	}
	if err := s.DB().Exec("UPDATE gotail_pages SET published_at = ? WHERE id = ?", set, p.ID).Error; err != nil {
		t.Fatal(err)
	}
	due, err := s.DueSchedules(ctx)
	if err != nil || len(due) != 1 {
		t.Fatal(due, err)
	}
	if err := s.PublishScheduled(ctx, p, due[0]); err != nil {
		t.Fatal(err)
	}
	if stored, err := s.GetPage(ctx, p.ID); err != nil || !stored.Live || !stored.PublishedAt.Equal(set) {
		t.Errorf("it is online since %v (%v), want %v", stored.PublishedAt, err, set)
	}
}

// The pages of a database that an older version has written, or has worked with in between.
func TestAnOlderDatabaseGetsTheNewColumns(t *testing.T) {
	s, root := newTestStore(t)
	ctx := context.Background()
	made := map[string]*SectionPage{}
	add := func(parent *page.BasePage, name string) *page.BasePage {
		p := &SectionPage{}
		p.Title, p.Slug = name, name
		if err := s.CreatePage(ctx, parent, p); err != nil {
			t.Fatal(err)
		}
		made[name] = p
		return &p.BasePage
	}
	news := add(root, "news")
	add(news, "online")
	add(news, "planned")
	add(add(news, "deep"), "deeper")
	add(news, "offline")
	tomorrow := time.Now().Add(24 * time.Hour)
	if err := errors.Join(s.Publish(ctx, made["online"]), s.Publish(ctx, made["offline"]), s.SchedulePublish(ctx, made["planned"], tomorrow, 0)); err != nil {
		t.Fatal(err)
	}
	what := func() (all []string) {
		t.Helper()
		var pages []page.BasePage
		if err := s.DB().Where("path <> 'root'").Order("path").Find(&pages).Error; err != nil {
			t.Fatal(err)
		}
		for _, p := range pages {
			all = append(all, fmt.Sprint(p.Slug, " below ", p.ParentID, " since ", p.PublishedAt != nil && p.PublishedAt.After(time.Now().Add(-time.Hour))))
		}
		return all
	}
	if err := s.DB().Exec("UPDATE gotail_pages SET live = ? WHERE slug = 'offline'", false).Error; err != nil { // the older version does no more
		t.Fatal(err)
	}
	want := []string{"news below 1 since false", "deep below 2 since false", "deeper below 5 since false", "offline below 2 since false",
		"online below 2 since true", "planned below 2 since true"}
	for _, before := range []string{
		"UPDATE gotail_pages SET parent_id = 0, published_at = NULL", // all is new
		"UPDATE gotail_pages SET parent_id = 1 WHERE depth > 1",      // it has moved some
	} {
		if err := s.DB().Exec(before).Error; err != nil {
			t.Fatal(err)
		}
		if err := page.MigrateExtras(s.DB()); err != nil {
			t.Fatal(err)
		}
		if got := what(); fmt.Sprint(got) != fmt.Sprint(want) {
			t.Errorf("after %s: %q, want %q", before, got, want)
		}
	}
	if s.DB().Migrator().HasIndex(&page.BasePage{}, "idx_gotail_pages_newest") {
		t.Error("the index that nobody uses any more is still there")
	}
}
