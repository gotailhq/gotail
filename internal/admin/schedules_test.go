package admin_test

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"gotail.org/core/auth"
	"gotail.org/core/hooks"
	"gotail.org/core/page"
	"gotail.org/core/rbac"
)

// scheduled is a site with a finished draft, and with what the tests of schedules do to it.
type scheduled struct {
	*testing.T
	env       *testEnv
	moderator string
	home, id  uint
	path      string
}

func newScheduled(t *testing.T) scheduled {
	t.Helper()
	env := newEnv(t)
	env.server.JobsRunSince(time.Now().Add(-time.Hour)) // a program that has been running for a while
	s := scheduled{T: t, env: env, moderator: addAccount(t, env, "mod@test.dev", rbac.RoleModerator), home: homePageID(t, env)}
	s.id = createPage(t, env, s.home, "News", "news")
	s.path = fmt.Sprint("/pages/", s.id)
	return s
}

func (s scheduled) call(session, method, path string, body any) (int, map[string]any) {
	s.Helper()
	w, out := doJSON(s.T, s.env, method, "/admin/api"+path, session, body)
	return w.Code, out
}

func (s scheduled) ok(session, method, path string, body any) map[string]any {
	s.Helper()
	code, out := s.call(session, method, path, body)
	if code >= 300 {
		s.Fatalf("%s %s: %d %v", method, path, code, out)
	}
	return out
}

func (s scheduled) refused(session, path string, body any, want int, text string) {
	s.Helper()
	if code, out := s.call(session, "POST", path, body); code != want || !strings.Contains(fmt.Sprint(out["error"]), text) {
		s.Errorf("%s: %d %v, want %d with %q", path, code, out, want, text)
	}
}

func (s scheduled) save(session, title string) map[string]any {
	s.Helper()
	return s.ok(session, "PUT", s.path, map[string]string{"title": title, "slug": "news", "body": "Text"})
}

func (s scheduled) schedule(session, at string) {
	s.Helper()
	s.ok(session, "POST", s.path+"/schedule", map[string]string{"at": at})
}

// page is what the editor's screen gets: the page, and the schedule in it.
func (s scheduled) page() (page, schedule map[string]any) {
	s.Helper()
	page = s.ok(s.env.editor, "GET", s.path, nil)["page"].(map[string]any)
	schedule, _ = page["schedule"].(map[string]any)
	return page, schedule
}

// late makes the pages due by so much, and lets the server publish them.
func (s scheduled) late(by time.Duration) {
	s.Helper()
	if err := s.env.db.Model(&page.Schedule{}).Where("failure = ''").UpdateColumn("at", time.Now().UTC().Add(-by)).Error; err != nil {
		s.Fatal(err)
	}
	s.env.server.PublishDue(context.Background())
}

// said is what the audit log has about pages, the newest first.
func (s scheduled) said() string {
	s.Helper()
	rows, _ := auditRows(s.T, s.env, s.env.admin, "per_page=100&object_type=page")
	var lines []string
	for _, row := range rows {
		lines = append(lines, fmt.Sprintf("%v by %v: %v (%v)", row["action"], row["user"], row["summary"], row["status"]))
	}
	return strings.Join(lines, "\n")
}

const newYear = "2100-01-01T08:00:00Z"

func TestAPageIsPublishedAtASetTime(t *testing.T) {
	s := newScheduled(t)
	editor, moderator := s.env.editor, s.moderator
	at := map[string]string{"at": newYear}

	s.refused(editor, s.path+"/schedule", at, http.StatusForbidden, "permission denied")
	s.refused(editor, s.path+"/unschedule", nil, http.StatusForbidden, "permission denied")
	s.refused(moderator, s.path+"/schedule", map[string]string{"at": "tomorrow"}, http.StatusBadRequest, "Choose a date and a time.")
	s.refused(moderator, s.path+"/schedule", map[string]string{"at": "2020-01-01T08:00:00Z"}, http.StatusBadRequest, "This time is over already.")
	s.refused(moderator, s.path+"/unschedule", nil, http.StatusBadRequest, "not scheduled any more")
	seen := s.save(editor, "News")["version"]
	s.save(editor, "Newer")
	s.refused(moderator, fmt.Sprint(s.path, "/schedule?version=", seen), at, http.StatusPreconditionFailed, "has changed since you opened it")
	unfinished := s.ok(editor, "POST", "/pages", map[string]string{"parent": fmt.Sprint(s.home), "content_type": "test.ReqPage", "title": "Unfinished", "slug": "unfinished"})["id"]
	s.refused(moderator, fmt.Sprintf("/pages/%v/schedule", unfinished), at, http.StatusBadRequest, "is required")

	s.schedule(moderator, "2100-01-01T10:00:00+02:00")
	if _, got := s.page(); got["at"] != newYear || got["set_by"] != "mod@test.dev" || got["own"] != false || got["failure"] != nil {
		t.Errorf("the page says %v", got)
	}
	rows := s.ok(editor, "GET", fmt.Sprint("/pages?parent_id=", s.home), nil)["rows"].([]any)
	for _, row := range rows {
		row := row.(map[string]any)
		if (row["schedule"] != nil) != (row["title"] == "Newer") {
			t.Errorf("the list says %v", row)
		}
	}
	dashboard := s.ok(editor, "GET", "/dashboard", nil)
	next := dashboard["scheduled"].([]any)
	if len(next) != 1 || next[0].(map[string]any)["title"] != "Newer" || next[0].(map[string]any)["location"] != "Home" {
		t.Errorf("the dashboard says %v", next)
	}
	for _, row := range dashboard["edited"].([]any) {
		row := row.(map[string]any)
		if (row["schedule"] != nil) != (row["title"] == "Newer") {
			t.Errorf("the pages that were edited last have %v", row)
		}
	}

	s.env.server.PublishDue(context.Background())
	if got, schedule := s.page(); got["live"] != false || schedule == nil {
		t.Errorf("it went live before its time: %v", got)
	}
	s.late(time.Minute)
	if got, schedule := s.page(); got["live"] != true || schedule != nil {
		t.Errorf("at its time the page is %v", got)
	}
	if next := s.ok(editor, "GET", "/dashboard", nil)["scheduled"].([]any); len(next) != 0 {
		t.Errorf("the dashboard still says %v", next)
	}
	history := s.ok(editor, "GET", s.path+"/revisions", nil)
	if newest := history["rows"].([]any)[0].(map[string]any); newest["id"] != history["published_id"] || newest["status"] != "published" {
		t.Errorf("the history says %v", history)
	}
	s.refused(moderator, s.path+"/schedule", at, http.StatusBadRequest, "visitors see this version already")
	want := "page.publish by mod@test.dev: Published page “Newer” at its set time (200)\n" +
		"page.schedule by mod@test.dev: Scheduled page “Newer” for " + newYear + " (200)"
	if got := s.said(); !strings.Contains(got, want) {
		t.Errorf("the audit log says\n%s\nwant in it\n%s", got, want)
	}
}

func TestWhateverCancelsAScheduleSaysSo(t *testing.T) {
	s := newScheduled(t)
	if first := s.save(s.env.editor, "News"); first["unscheduled"] != nil {
		t.Errorf("nothing was scheduled, and the answer says %v", first["unscheduled"])
	}
	for i, c := range []struct {
		action, by string
		do         func() map[string]any
	}{
		{"page.update", "editor@test.dev", func() map[string]any { return s.save(s.env.editor, "Edited") }},
		{"page.revision.restore", "editor@test.dev", func() map[string]any {
			older := revisionsOf(t, s.env, "/admin/api"+s.path)[1]
			return s.ok(s.env.editor, "POST", fmt.Sprintf("%s/revisions/%v/restore", s.path, older["id"]), nil)
		}},
		{"page.reject", "mod@test.dev", func() map[string]any {
			return s.ok(s.moderator, "POST", s.path+"/send-back", map[string]string{"comment": "A source, please"})
		}},
		{"page.discard", "mod@test.dev", func() map[string]any { return s.ok(s.moderator, "POST", s.path+"/discard", nil) }},
		{"page.unpublish", "mod@test.dev", func() map[string]any { return s.ok(s.moderator, "POST", s.path+"/unpublish", nil) }},
		{"page.unpublish", "admin@test.dev", func() map[string]any {
			out := s.ok(s.env.admin, "POST", "/pages/bulk", map[string]any{"action": "unpublish", "ids": []uint{s.id}})
			return out["results"].([]any)[0].(map[string]any)
		}},
	} {
		s.ok(s.moderator, "POST", s.path+"/publish", nil)
		s.save(s.env.editor, fmt.Sprint("News ", i))
		s.ok(s.env.editor, "POST", s.path+"/submit", map[string]string{})
		s.schedule(s.moderator, newYear) // while others have the page open
		if got := c.do(); got["unscheduled"] != newYear {
			t.Errorf("%s by %s is answered with %v", c.action, c.by, got)
		}
		if _, schedule := s.page(); schedule != nil {
			t.Errorf("%s by %s: the page still says %v", c.action, c.by, schedule)
		}
		says := func(line string) bool {
			return strings.HasPrefix(line, c.action+" by "+c.by) && strings.HasSuffix(line, ", so it no longer goes live on "+newYear+" (200)")
		}
		if got := s.said(); !slices.ContainsFunc(strings.Split(got, "\n"), says) {
			t.Errorf("%s by %s: the audit log says\n%s", c.action, c.by, got)
		}
	}
	if got := s.save(s.env.editor, "Edited again"); got["unscheduled"] != nil {
		t.Errorf("an edit without a schedule is answered with %v", got["unscheduled"])
	}

	s.schedule(s.moderator, newYear)
	s.ok(s.moderator, "POST", s.path+"/unschedule", nil)
	if _, schedule := s.page(); schedule != nil {
		t.Errorf("the schedule is still there: %v", schedule)
	}
	if got, want := s.said(), "page.unschedule by mod@test.dev: Cancelled the schedule of page “Edited again” (200)"; !strings.Contains(got, want) {
		t.Errorf("the audit log says\n%s\nwant in it\n%s", got, want)
	}
}

// A page whose time comes in the trash bin does not go live at once when it is back.
func TestAMissedTimeIsToldWhenThePageIsBack(t *testing.T) {
	s := newScheduled(t)
	below := createPage(t, s.env, s.id, "Below", "below")
	s.schedule(s.moderator, newYear)
	s.ok(s.moderator, "POST", fmt.Sprintf("/pages/%d/schedule", below), map[string]string{"at": newYear})
	const missed = "2026-01-01T08:00:00Z"
	at, _ := time.Parse(time.RFC3339, missed)
	if err := s.env.db.Model(&page.Schedule{}).Where("1 = 1").UpdateColumn("at", at).Error; err != nil {
		t.Fatal(err)
	}
	out := restore(t, s.env, s.moderator, throwAway(t, s.env, s.moderator, s.path[1:]), nil)
	if got, schedule := s.page(); out["unscheduled"] != missed || out["missed_below"] != 1.0 || got["live"] != false || schedule != nil {
		t.Errorf("the answer is %v, and the page %v", out, got)
	}
	if got, want := s.said(), "Restored from the trash bin: page “News”, after its time to go live on "+missed+" (200)"; !strings.Contains(got, want) {
		t.Errorf("the audit log says\n%s\nwant in it\n%s", got, want)
	}
}

// Several pages go live at the same time, and while the first one does, somebody deletes the next.
func TestAPageThatIsDeletedAtItsTimeHasNotFailed(t *testing.T) {
	s := newScheduled(t)
	s.save(s.moderator, "News before a deletion")
	s.schedule(s.moderator, newYear)
	next := fmt.Sprint("pages/", createPage(t, s.env, s.home, "Next", "next"))
	s.ok(s.moderator, "POST", "/"+next+"/schedule", map[string]string{"at": newYear})
	var entry string
	hooks.AfterPublish(func(_ context.Context, p *testPage) error {
		if p.Title == "News before a deletion" {
			entry = throwAway(t, s.env, s.moderator, next)
		}
		return nil
	})
	s.late(time.Minute)
	if s.path = "/" + next; strings.Contains(s.said(), "Next” at its set time") {
		t.Errorf("the audit log says\n%s", s.said())
	}
	out := restore(t, s.env, s.moderator, entry, nil)
	if got, schedule := s.page(); out["unscheduled"] == nil || got["live"] != false || schedule != nil {
		t.Errorf("the answer is %v, the page %v, and its schedule %v", out, got, schedule)
	}
}

// At the set time a page goes live as if whoever has set it pressed the button at that moment.
func TestAPageGoesLiveOnlyForWhoMayStillPublish(t *testing.T) {
	const otherwise = " Somebody else has to publish the page or choose another time."
	account := func(s scheduled) string { return fmt.Sprint("/users/", accountID(s.T, s.env, "mod@test.dev")) }
	change := func(values map[string]string) func(s scheduled) {
		return func(s scheduled) { s.ok(s.env.admin, "PUT", account(s), values) }
	}
	for name, c := range map[string]struct {
		lose func(s scheduled)
		who  string
		want string
	}{
		"in another group": {change(map[string]string{"email": "mod@test.dev", "first_name": "Yann", "role": rbac.RoleEditor, "is_active": "1"}),
			"mod@test.dev", "Yann set this time, and may not publish any more." + otherwise},
		"in a group without the admin": {func(s scheduled) { setGroup(s.T, s.env, "mod@test.dev", rbac.PermPagePublish) },
			"mod@test.dev", "mod@test.dev set this time, and may not publish any more." + otherwise},
		"switched off": {change(map[string]string{"email": "mod@test.dev", "role": rbac.RoleModerator, "is_active": ""}),
			"mod@test.dev", "mod@test.dev set this time, and may not publish any more." + otherwise},
		"deleted": {func(s scheduled) { s.ok(s.env.admin, "DELETE", account(s), nil) },
			"#3", "The account that set this time is gone." + otherwise},
	} {
		t.Run(name, func(t *testing.T) {
			s := newScheduled(t)
			s.save(s.env.editor, "News")
			s.schedule(s.moderator, newYear)
			other := createPage(t, s.env, s.home, "Other", "other")
			s.ok(s.env.admin, "POST", fmt.Sprintf("/pages/%d/publish", other), nil)
			s.ok(s.env.editor, "PUT", fmt.Sprint("/pages/", other), map[string]string{"title": "Newer", "slug": "other"})
			s.ok(s.env.admin, "POST", fmt.Sprintf("/pages/%d/schedule", other), map[string]string{"at": newYear})

			c.lose(s)
			if _, schedule := s.page(); schedule["failure"] != c.want || schedule["at"] != newYear {
				t.Errorf("as soon as that is known, the page says %v", schedule)
			}
			for range 2 { // it is not tried again
				s.late(time.Second)
			}
			if got, schedule := s.page(); got["live"] != false || schedule["failure"] != c.want {
				t.Errorf("at its time the page is %v", got)
			}
			if got := s.ok(s.env.editor, "GET", fmt.Sprint("/pages/", other), nil)["page"].(map[string]any); got["title"] != "Newer" || got["has_unpublished_changes"] == true {
				t.Errorf("the other page has to go live all the same: %v", got)
			}
			want := "page.publish by " + c.who + ": Could not publish page “News” at its set time (400)"
			if got := s.said(); strings.Count(got, want) != 1 {
				t.Errorf("the audit log says\n%s\nwant once in it\n%s", got, want)
			}

			s.schedule(s.env.admin, newYear)
			s.late(time.Second)
			if got, schedule := s.page(); got["live"] != true || schedule != nil {
				t.Errorf("once somebody else has set the time, the page is %v", got)
			}
		})
	}
}

func TestAnEditEndsAFailure(t *testing.T) {
	s := newScheduled(t)
	s.save(s.env.editor, "News")
	s.schedule(s.moderator, newYear)
	setGroup(t, s.env, "mod@test.dev")
	s.late(time.Second)
	if _, schedule := s.page(); schedule["failure"] == nil {
		t.Fatalf("the page says %v", schedule)
	}
	if got := s.save(s.env.editor, "Newer"); got["unscheduled"] != nil || got["page"].(map[string]any)["schedule"] != nil {
		t.Errorf("after an edit the page still says %v, %v", got["unscheduled"], got["page"])
	}
}

func TestWithoutJobsNobodyIsPromisedAnything(t *testing.T) {
	env := newEnv(t)
	s := scheduled{T: t, env: env, home: homePageID(t, env)}
	s.id = createPage(t, env, s.home, "News", "news")
	s.path = fmt.Sprint("/pages/", s.id)
	s.save(env.editor, "News")
	const why = "This site does not publish pages by itself. Whoever runs it has to call app.StartJobs()."
	s.refused(env.admin, s.path+"/schedule", map[string]string{"at": newYear}, http.StatusNotImplemented, why)
	scheduleByCode(s, 0)
	if _, schedule := s.page(); schedule["failure"] != why {
		t.Errorf("what code has scheduled says %v", schedule)
	}
}

func TestATroubleOfTheServerIsTriedAgain(t *testing.T) {
	s := newScheduled(t)
	s.save(s.env.editor, "News")
	s.schedule(s.moderator, newYear)
	inTrouble := func(late time.Duration) {
		t.Helper()
		table := page.ExtrasTableName("test.TestPage")
		if err := s.env.db.Migrator().RenameTable(table, "away"); err != nil {
			t.Fatal(err)
		}
		s.late(late)
		if err := s.env.db.Migrator().RenameTable("away", table); err != nil {
			t.Fatal(err)
		}
	}
	inTrouble(time.Minute)
	if got, schedule := s.page(); got["live"] != false || schedule == nil || schedule["failure"] != nil {
		t.Errorf("after a trouble of the server the page is %v", got)
	}
	s.late(time.Minute)
	if got, _ := s.page(); got["live"] != true {
		t.Errorf("once that is over the page is %v", got)
	}

	s.save(s.env.editor, "Newer")
	s.schedule(s.moderator, newYear)
	s.env.server.JobsRunSince(time.Now()) // it was down at that time, and this is the first attempt
	inTrouble(time.Hour)
	if _, schedule := s.page(); schedule["failure"] != nil {
		t.Errorf("after a downtime the page has one attempt only: %v", schedule)
	}
	s.env.server.JobsRunSince(time.Now().Add(-time.Hour))
	inTrouble(time.Hour)
	if _, schedule := s.page(); schedule["failure"] != "Something went wrong on the server. Its log has the details. Publish the page now or choose another time." {
		t.Errorf("an hour later the page says %v", schedule)
	}
}

// While the programs are replaced one after the other, an old one may be the first to look.
func TestAPlannedPageIsLeftToTheProgramThatKnowsItsType(t *testing.T) {
	const known, unknown = "test.TestPage", "test.NewPage"
	s := newScheduled(t)
	change := func(from, to string) {
		t.Helper()
		if err := s.env.db.Exec("UPDATE gotail_pages SET content_type = ? WHERE content_type = ?", to, from).Error; err != nil {
			t.Fatal(err)
		}
	}
	s.save(s.env.editor, "News")
	s.ok(s.moderator, "POST", s.path+"/publish", nil)
	for _, by := range []time.Duration{time.Minute, time.Hour} {
		s.save(s.env.editor, fmt.Sprint("Newer by ", by))
		s.schedule(s.moderator, newYear)
		change(known, unknown)
		s.late(by)
		if got, schedule := s.page(); by == time.Minute && (got["has_unpublished_changes"] != true || schedule == nil || schedule["failure"] != nil) {
			t.Errorf("the other program has had no time for it: %v", got)
		} else if by == time.Hour && schedule["failure"] != "The project no longer has the type of this page. It can only be moved or deleted." {
			t.Errorf("nobody else has published it: %v", got)
		}
		change(unknown, known)
		s.late(time.Minute)
		if got, schedule := s.page(); by == time.Minute && (got["has_unpublished_changes"] == true || schedule != nil) {
			t.Errorf("the program that knows it has left the page as it is: %v", got)
		}
	}
}

// Drafts go on naming a field that the project has removed.
func TestAPlannedPageIsOnTimeAfterAFieldIsGone(t *testing.T) {
	s := newScheduled(t)
	s.save(s.env.editor, "News")
	s.ok(s.moderator, "POST", s.path+"/publish", nil)
	s.save(s.env.editor, "Newer")
	if err := s.env.db.Exec("UPDATE gotail_page_drafts SET data = replace(data, ?, ?)", `"Fields":{`, `"Fields":{"gone":{"Text":"Old"},`).Error; err != nil {
		t.Fatal(err)
	}
	s.schedule(s.moderator, newYear)
	s.late(time.Second)
	if got, schedule := s.page(); got["has_unpublished_changes"] == true || schedule != nil || got["title"] != "Newer" {
		t.Errorf("a second later it is %v, planned for %v", got, schedule)
	}
}

func TestAHookKnowsWhoHasSetTheTime(t *testing.T) {
	s := newScheduled(t)
	var heard []string
	hear := func(ctx context.Context, p *testPage) error {
		if p.ID != s.id || p.Slug != "news-of-the-hook" {
			return nil // of a test that runs beside this one
		}
		heard = append(heard, auth.SessionFrom(ctx).Email+" "+auth.SessionFrom(ctx).Role)
		if len(heard) == 1 {
			panic("the hook is broken")
		}
		return errors.New("the hook has failed")
	}
	hooks.AfterPublish(hear)
	hooks.AfterUpdate(hear)
	for range 2 {
		s.ok(s.env.editor, "PUT", s.path, map[string]string{"title": fmt.Sprint("News ", len(heard)), "slug": "news-of-the-hook"})
		s.schedule(s.moderator, newYear)
		s.late(time.Minute)
		if got, schedule := s.page(); got["live"] != true || got["has_unpublished_changes"] == true || schedule != nil {
			t.Errorf("after a hook that fails the page is %v", got)
		}
	}
	if got := strings.Join(heard, ", "); got != "mod@test.dev moderator, mod@test.dev moderator" {
		t.Errorf("the hook heard %q", got)
	}
}

func scheduleByCode(s scheduled, by uint) {
	s.Helper()
	pages := page.NewStore(s.env.db)
	p, err := pages.GetDraft(s.Context(), s.id)
	if err == nil {
		err = pages.SchedulePublish(s.Context(), p, time.Now().Add(time.Hour), by)
	}
	if err != nil {
		s.Fatal(err)
	}
}

func TestCodeSchedulesAPageForNobody(t *testing.T) {
	s := newScheduled(t)
	s.save(s.env.editor, "News of nobody")
	isSignedIn := false
	hooks.AfterPublish(func(ctx context.Context, p *testPage) error {
		isSignedIn = isSignedIn || p.Title == "News of nobody" && auth.SessionFrom(ctx) != nil
		return nil
	})
	scheduleByCode(s, 0)
	s.late(time.Minute)
	if got, _ := s.page(); got["live"] != true || isSignedIn {
		t.Errorf("the page is %v, and the hook has an account: %v", got, isSignedIn)
	}
	if want := "page.publish by <nil>: Published page “News of nobody” at its set time (200)"; !strings.Contains(s.said(), want) {
		t.Errorf("the audit log says\n%s\nwant in it\n%s", s.said(), want)
	}
}

// Publish takes a page from code without what the form asks for, so SchedulePublish does too, and not only until the night.
func TestCodeSchedulesWhatItMayPublish(t *testing.T) {
	s := newScheduled(t)
	unfinished := map[string]string{"parent": fmt.Sprint(s.home), "content_type": "test.ReqPage", "title": "Unfinished", "slug": "unfinished"}
	s.id = uint(s.ok(s.env.editor, "POST", "/pages", unfinished)["id"].(float64))
	s.path = fmt.Sprint("/pages/", s.id)
	scheduleByCode(s, accountID(t, s.env, "mod@test.dev"))
	s.late(time.Second)
	if got, schedule := s.page(); got["live"] != true || schedule != nil {
		t.Errorf("at its time the page is %v", got)
	}
}
