package gotail

import (
	"cmp"
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"net"
	"net/http"
	"os"
	"os/signal"
	"runtime/debug"
	"strings"
	"sync"
	"syscall"
	"time"

	"gorm.io/gorm"

	"gotail.org/core/audit"
	"gotail.org/core/auth"
	"gotail.org/core/versioning"
	"gotail.org/internal/serve"
	"gotail.org/internal/site"
	"gotail.org/internal/terminal"
	"gotail.org/internal/update"
)

// Run serves the app on addr until SIGINT or SIGTERM. Call Setup first.
func (a *App) Run(addr string) error { return a.RunWith(addr, a.Handler()) }

// RunWith is Run with a router of your own in front, which passes on to Handler what is GoTail's.
func (a *App) RunWith(addr string, handler http.Handler) error {
	if !a.setupDone.Load() {
		panic("gotail: the app is not prepared: call app.Setup() before app.Run()")
	}
	l, err := net.Listen("tcp", addr)
	if err != nil {
		return err
	}
	a.StartJobs()
	defer a.stopJobs()
	out := terminal.To(os.Stdout)
	out.Start(a.startMessage(addr))
	handler = site.MarkPreviews(handler)
	if a.cfg.Debug {
		handler = out.Requests(handler)
	}
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	context.AfterFunc(ctx, stop) // a second signal ends the program at once
	defer stop()
	err = serve.Until(ctx, l, handler, a.cfg.Logger, out.Say)
	a.stopJobs()
	if err == nil {
		out.Say("Stopped.")
	}
	return err
}

// Handler returns the whole app as an http.Handler, for serving it from your own server.
func (a *App) Handler() http.Handler { return a.withSecurityHeaders(site.MarkPreviews(a.mux)) }

// withSecurityHeaders adds the security headers to every response. It sets no content
// security policy, because only the project knows what its templates load.
func (a *App) withSecurityHeaders(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		// A guessed type could turn an uploaded file into a script on this origin.
		h.Set("X-Content-Type-Options", "nosniff")
		// Framing the admin would allow clickjacking.
		h.Set("X-Frame-Options", "DENY")
		// Other sites see the origin, never the path or the query.
		h.Set("Referrer-Policy", "strict-origin-when-cross-origin")
		// Only for an HTTPS site: browsers then refuse plain HTTP for a year.
		if strings.HasPrefix(strings.ToLower(a.cfg.BaseURL), "https://") {
			h.Set("Strict-Transport-Security", "max-age=31536000; includeSubDomains")
		}
		next.ServeHTTP(w, r)
	})
}

var programStarted = time.Now()

func (a *App) startMessage(addr string) terminal.Start {
	base := a.publicBase(addr)
	s := terminal.Start{Name: a.cfg.SiteName, Took: time.Since(programStarted), Admin: base + "/admin/", FirstAccount: a.setupLink(addr)}
	if v := update.Running(); v != "" {
		s.Version = "v" + v
	}
	front, _ := http.NewRequest(http.MethodGet, "/", nil)
	if _, answers := a.mux.Handler(front); answers != "" {
		s.Site = base + "/"
	}
	return s
}

// publicBase is Config.BaseURL, or the address the server listens on.
func (a *App) publicBase(addr string) string {
	return cmp.Or(strings.TrimRight(a.cfg.BaseURL, "/"), serve.Address(addr))
}

// setupLink returns the link for creating the first admin, or "" when a superuser
// exists. The token is only printed to stdout, so that no visitor can use the endpoint.
func (a *App) setupLink(addr string) string {
	if a.adminSrv == nil {
		return ""
	}
	n, err := auth.CountSuperusers(context.Background(), a.db)
	if err != nil || n > 0 {
		return ""
	}
	token := rand.Text() // whoever has it becomes a superuser
	a.adminSrv.SetSetupToken(token)

	return a.publicBase(addr) + "/admin/setup?token=" + token
}

// StartJobs does until Close what nobody has to press a button for. It publishes pages at the
// time that was set for them, and once a day it removes what is too old: entries of the audit
// log, what is in the trash bin, revisions and sessions that have ended. At the start, and then from
// time to time, it puts right what a crash has left behind: in the search, and files of deleted or
// replaced pictures and documents that are still online. It also looks for a newer GoTail once a day, unless
// Config.DisableUpdateCheck is set. Run calls it; an app that serves Handler itself must do so too,
// after Setup.
func (a *App) StartJobs() {
	ctx, stop := context.WithCancel(a.open)
	a.safely(func() { a.cleanUp(ctx) }) // not in the goroutine: callers may rely on the first pass being done
	var jobs sync.WaitGroup
	jobs.Go(func() { a.repeat(ctx, 24*time.Hour, a.cleanUp) })
	jobs.Go(func() { a.repeat(ctx, time.Minute, func(ctx context.Context) { a.intoOneFile(ctx, "PASSIVE") }) })
	jobs.Go(func() { // the site does not wait for them: a storage somewhere else is asked for every deleted file
		for _, job := range []func(context.Context){a.finishDeleting, a.emptyTrash} {
			a.safely(func() { job(ctx) })
		}
		a.repeat(ctx, 24*time.Hour, func(ctx context.Context) {
			a.finishDeleting(ctx)
			a.emptyTrash(ctx)
		})
	})
	jobs.Go(func() { a.repeat(ctx, time.Minute, a.settleFiles) }) // finishDeleting does it at the start
	if a.beFirst != nil {
		jobs.Go(func() {
			for ctx.Err() == nil {
				a.safely(func() { a.beFirst(ctx) }) // which only returns at the end
			}
		})
	}
	if a.adminSrv != nil {
		a.adminSrv.JobsRunSince(time.Now())
		jobs.Go(func() {
			a.safely(func() { a.adminSrv.PublishDue(ctx) }) // what was due while the program was not running
			a.repeat(ctx, 10*time.Second, a.adminSrv.PublishDue)
		})
		jobs.Go(func() {
			a.safely(func() { a.refreshSearch(ctx) }) // the program may have been killed right after a change
			a.repeat(ctx, time.Hour, a.refreshSearch)
		})
		jobs.Go(func() {
			a.safely(func() {
				a.adminSrv.Updates.Run(ctx, func(err error) { a.logger.Info("gotail: looking for a newer version", "error", err) })
			})
		})
	}
	a.stopJobs = sync.OnceFunc(func() {
		stop()
		ended := make(chan struct{})
		go func() {
			defer close(ended)
			jobs.Wait()
			if a.adminSrv != nil {
				a.adminSrv.Publishing.Wait() // a page is published with its signals, its history and the audit log
			}
		}()
		select {
		case <-ended:
		case <-time.After(30 * time.Second): // a signal hangs
		}
		a.intoOneFile(context.Background(), "TRUNCATE")
	})
}

// intoOneFile moves what SQLite has in its -wal file, see useWAL, into the database itself. That file can hold the work of days
// otherwise, and whoever copies the database alone would miss it. PASSIVE keeps nobody waiting, TRUNCATE leaves nothing.
func (a *App) intoOneFile(ctx context.Context, how string) {
	if a.db.Dialector.Name() != "sqlite" {
		return
	}
	if err := a.db.WithContext(ctx).Exec("PRAGMA wal_checkpoint(" + how + ")").Error; err != nil && ctx.Err() == nil {
		a.logger.Warn("gotail: moving the changes into the SQLite file", "error", err)
	}
}

func (a *App) finishDeleting(ctx context.Context) {
	if err := a.mediaStore.FinishDeleting(ctx); err != nil && ctx.Err() == nil {
		a.logger.Error("gotail: tidying up the files of pictures and documents", "error", err)
	}
}

func (a *App) settleFiles(ctx context.Context) {
	if err := a.mediaStore.Settle(ctx); err != nil && ctx.Err() == nil {
		a.logger.Error("gotail: taking files offline that were replaced or deleted, or restoring them", "error", err)
	}
}

func (a *App) refreshSearch(ctx context.Context) {
	if err := a.search.Refresh(ctx); err != nil && ctx.Err() == nil {
		a.logger.Error("gotail: bringing the search index up to date", "error", err)
	}
	if err := a.references.Keep(a.db.WithContext(ctx)); err != nil && ctx.Err() == nil {
		a.logger.Error("gotail: making the index of lists anew", "error", err)
	}
}

// countRows lets SQLite know which index is worth it. PostgreSQL does that by itself.
func (a *App) countRows(ctx context.Context) {
	if a.db.Dialector.Name() != "sqlite" {
		return
	}
	err := a.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		// All connections look at the numbers again when their table is a new one.
		return errors.Join(tx.Exec("DROP TABLE IF EXISTS sqlite_stat1").Error, tx.Exec("ANALYZE").Error)
	})
	if err != nil {
		a.logger.Warn("gotail: counting the rows for SQLite", "error", err)
	}
}

func (a *App) repeat(ctx context.Context, every time.Duration, job func(context.Context)) {
	ticker := time.NewTicker(every)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			a.safely(func() { job(ctx) })
		}
	}
}

// safely runs a job in which nobody else would catch a panic, because no request is around it: the program would end. A log of the project
// may panic itself.
func (a *App) safely(job func()) {
	defer func() {
		if v := recover(); v != nil {
			defer func() { _ = recover() }()
			fmt.Fprintf(os.Stderr, "gotail: a job has panicked: %v\n%s", v, debug.Stack())
			a.logger.Error("gotail: a job has panicked", "error", v)
		}
	}()
	job()
}

// cleanUp removes what the database can remove alone.
func (a *App) cleanUp(ctx context.Context) {
	defer a.countRows(ctx)
	const patience = 30 * time.Second // the site waits for the first time
	if days := a.cfg.AuditRetentionDays; days >= 0 && !a.cfg.DisableAudit {
		a.remove(ctx, patience, "old entries of the audit log", func(ctx context.Context) (int64, error) {
			return audit.NewStore(a.db).PurgeBefore(ctx, time.Now().UTC().AddDate(0, 0, -days))
		})
	}
	a.remove(ctx, patience, "old revisions", func(ctx context.Context) (int64, error) {
		return versioning.NewStore(a.db).PruneToMaxPerObject(ctx, a.cfg.RevisionMaxPerObject) // nothing below 1
	})
	a.remove(ctx, patience, "sessions that have ended", a.sessions.PruneExpired)
}

func (a *App) emptyTrash(ctx context.Context) {
	days := a.cfg.TrashRetentionDays
	if days < 0 {
		return
	}
	before := time.Now().UTC().AddDate(0, 0, -days)
	if a.adminSrv != nil {
		a.remove(ctx, time.Hour, "what was in the trash bin for too long", func(ctx context.Context) (int64, error) {
			return a.adminSrv.EmptyTrash(ctx, func(q *gorm.DB) *gorm.DB { return q.Where("deleted_at < ?", before) })
		})
	}
	a.remove(ctx, time.Hour, "files that were replaced long ago", func(ctx context.Context) (int64, error) { return a.mediaStore.DropFormer(ctx, before) })
}

func (a *App) remove(ctx context.Context, patience time.Duration, what string, old func(context.Context) (int64, error)) {
	inTime, cancel := context.WithTimeout(ctx, patience)
	defer cancel()
	n, err := old(inTime)
	if err != nil && ctx.Err() == nil {
		a.logger.Error("gotail: removing "+what, "error", err)
	} else if n > 0 {
		a.logger.Info("gotail: removed "+what, "count", n)
	}
}
