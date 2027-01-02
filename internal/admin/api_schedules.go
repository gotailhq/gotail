package admin

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"net/http"
	"os"
	"runtime/debug"
	"time"

	"gotail.org/core/audit"
	"gotail.org/core/auth"
	"gotail.org/core/page"
	"gotail.org/core/rbac"
	"gotail.org/internal/refusal"
)

type scheduleView struct {
	At      string `json:"at"`
	SetBy   string `json:"set_by"`
	SetAt   string `json:"set_at"`
	Own     bool   `json:"own"`               // set by the signed-in account
	Failure string `json:"failure,omitempty"` // why the page could not go live then, or never will
}

// noLongerLive is what the audit log adds to a change, with the time.
const noLongerLive = ", so it no longer goes live on "

// unscheduledAt is when p was going to go live before the change that was just made, or "".
func unscheduledAt(p page.PageInterface) string {
	if was := p.GetBasePage().Unscheduled(); was != nil {
		return fmtTime(&was.At)
	}
	return ""
}

// withUnscheduled tells the answer to a change, and the audit log, what unscheduledAt says.
func withUnscheduled(ctx context.Context, answer H, at string) H {
	if at != "" {
		answer["unscheduled"] = at
		auditAlso(ctx, noLongerLive+at)
	}
	return answer
}

const noJobs = "This site does not publish pages by itself. Whoever runs it has to call app.StartJobs()."

// JobsRunSince tells the admin that somebody calls PublishDue, and since when.
func (s *Server) JobsRunSince(t time.Time) { s.jobs.Store(&t) }

func (s *Server) jobsSince() (t time.Time) {
	if since := s.jobs.Load(); since != nil {
		t = *since
	}
	return t
}

// hindrance is why a page will not go live by itself as things are now, or "". setBy has set the time.
func (s *Server) hindrance(setBy uint, accounts map[uint]auth.User) string {
	account, exists := accounts[setBy]
	may := func(perm rbac.Perm) bool { return account.IsSuperuser || s.Enforcer.HasPerm(account.Role, perm) }
	why := ""
	switch {
	case s.jobsSince().IsZero():
		return noJobs
	case setBy == 0: // code has set the time
		return ""
	case !exists:
		why = "The account that set this time is gone."
	case !account.IsActive || !may(rbac.PermAdminAccess) || !may(rbac.PermPagePublish):
		why = nameOf(account) + " set this time, and may not publish any more."
	default:
		return ""
	}
	return why + " Somebody else has to publish the page or choose another time."
}

func (s *Server) addSchedules(ctx context.Context, rows []pageRow) error {
	ids := make([]uint, len(rows))
	for i, row := range rows {
		ids[i] = row.ID
	}
	schedules, err := s.Pages.Schedules(ctx, ids)
	if err != nil || len(schedules) == 0 {
		return err
	}
	setBy := make([]uint, 0, len(schedules))
	for _, schedule := range schedules {
		setBy = append(setBy, schedule.SetBy)
	}
	accounts, err := s.accountsOf(ctx, setBy)
	if err != nil {
		return err
	}
	for i, row := range rows {
		if set, ok := schedules[row.ID]; ok {
			rows[i].Schedule = &scheduleView{
				At: fmtTime(&set.At), SetBy: nameOf(accounts[set.SetBy]), SetAt: fmtTime(&set.SetAt),
				Own: set.SetBy == accountID(ctx), Failure: cmp.Or(set.Failure, s.hindrance(set.SetBy, accounts)),
			}
		}
	}
	return nil
}

// scheduledPages are the pages that go live next, after those that could not.
func (s *Server) scheduledPages(ctx context.Context) ([]pageRow, error) {
	next, err := s.Pages.NextSchedules(ctx, 10)
	if err != nil {
		return nil, err
	}
	ids := make([]uint, len(next))
	for i, schedule := range next {
		ids[i] = schedule.PageID
	}
	rows, err := s.placedRows(ctx, ids)
	if err != nil {
		return nil, err
	}
	return rows, s.addSchedules(ctx, rows)
}

func (s *Server) apiPageSchedule(w http.ResponseWriter, r *http.Request) {
	var in struct {
		At string `json:"at"`
	}
	if !s.readJSON(w, r, &in) {
		return
	}
	_, obj, ok := s.loadPage(w, r)
	if !ok {
		return
	}
	at, err := time.Parse(time.RFC3339, in.At)
	if err != nil {
		apiError(w, http.StatusBadRequest, "Choose a date and a time.")
		return
	}
	auditAlso(r.Context(), " for "+fmtTime(&at))
	if s.jobsSince().IsZero() {
		apiError(w, http.StatusNotImplemented, noJobs)
		return
	}
	if err := checkPublishable(obj); err != nil {
		s.saveError(w, r, err)
		return
	}
	if err := s.Pages.SchedulePublish(r.Context(), obj, at, accountID(r.Context()), s.asSeen(r, obj)); err != nil {
		s.saveError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, H{"message": "Page scheduled"})
}

func (s *Server) apiPageUnschedule(w http.ResponseWriter, r *http.Request) {
	_, obj, ok := s.loadPage(w, r)
	if !ok {
		return
	}
	if err := s.Pages.CancelSchedule(r.Context(), obj); err != nil {
		s.saveError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, H{"message": "Schedule cancelled"})
}

// patience is how long a page is tried again when the server is in trouble, and how long the
// signals of a page may take.
const patience = 5 * time.Minute

// PublishDue publishes the pages whose time has come. App.StartJobs calls it every few seconds.
func (s *Server) PublishDue(ctx context.Context) {
	due, err := s.Pages.DueSchedules(ctx)
	if err != nil && ctx.Err() == nil {
		s.logf("looking for pages to publish: %v", err)
	}
	for _, schedule := range due {
		if ctx.Err() != nil {
			return
		}
		done := make(chan struct{})
		s.Publishing.Go(func() {
			defer close(done)
			defer func() { // publishScheduled has one for the page, and this one is for the log of the project, which may panic itself
				if v := recover(); v != nil {
					fmt.Fprintf(os.Stderr, "gotail: publishing page %d at its set time: panic: %v\n%s", schedule.PageID, v, debug.Stack())
				}
			}()
			s.publishAtItsTime(context.WithoutCancel(ctx), schedule) // what has begun is finished
		})
		select {
		case <-done:
		case <-time.After(10 * time.Second): // a signal takes long, and the other pages do not wait for it
		}
	}
}

func (s *Server) publishAtItsTime(ctx context.Context, due page.Schedule) {
	entry := audit.Entry{Action: "page.publish", ObjectType: "page", ObjectID: &due.PageID, Status: http.StatusOK}
	if due.SetBy != 0 { // else code has set the time
		entry.UserID = &due.SetBy
	}
	isPatient := min(time.Since(due.At), time.Since(s.jobsSince())) < patience
	title, err := s.publishScheduled(ctx, due)
	if errors.Is(err, page.ErrNotScheduled) || errors.Is(err, page.ErrNotFound) {
		return // an edit or another server was faster, or somebody has just deleted the page
	}
	if isPatient && errors.Is(err, page.ErrUnknownType) {
		return // another program may know it
	}
	details := map[string]any{"scheduled": fmtTime(&due.At)}
	if err != nil {
		s.logf("publishing page %d at its set time: %v", due.PageID, err)
		status, reason, _ := reasonOf(err)
		if status == 0 {
			status, reason = s.refusedByDatabase(http.MethodPost, err)
		}
		if status == 0 && isPatient {
			return // the next call tries it again
		}
		entry.Status = cmp.Or(status, http.StatusInternalServerError)
		reason = cmp.Or(reason, serverFailure+" Publish the page now or choose another time.")
		failed, err := s.Pages.FailSchedule(ctx, due, reason)
		if err != nil {
			s.logf("keeping why page %d was not published: %v", due.PageID, err)
		}
		if !failed {
			return
		}
		details["error"] = reason
	}
	if s.DisableAudit {
		return
	}
	entry.Details = audit.Details(auditSummary(entry.Action, "page", title, err != nil)+" at its set time", details)
	if err := s.audit.Record(ctx, entry); err != nil {
		s.logf("audit: %v", err)
	}
}

// publishScheduled does what the publish button does for the account that has set the time. No
// request is around it that would catch a panic.
func (s *Server) publishScheduled(ctx context.Context, due page.Schedule) (title string, err error) {
	defer func() {
		if v := recover(); v != nil {
			err = fmt.Errorf("panic: %v\n%s", v, debug.Stack())
		}
	}()
	obj, err := s.Pages.GetDraft(ctx, due.PageID)
	if err != nil {
		return "", err
	}
	title = obj.GetBasePage().Title
	accounts, err := s.accountsOf(ctx, []uint{due.SetBy})
	if err != nil {
		return title, err
	}
	s.roles.WatchPolicies(ctx)
	if why := s.hindrance(due.SetBy, accounts); why != "" {
		return title, refusal.New("%s", why)
	}
	if by, ok := accounts[due.SetBy]; ok {
		ctx = auth.WithSession(ctx, &auth.Session{UserID: by.ID, Email: by.Email, Superuser: by.IsSuperuser, Role: by.Role})
	}
	limited, stop := context.WithTimeout(ctx, patience) // for a signal that waits without an end
	defer stop()
	return title, s.publishing(ctx).PublishScheduled(limited, obj, due)
}
