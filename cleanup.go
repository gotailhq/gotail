package gotail

import (
	"context"
	"time"

	"gotail.org/core/audit"
	"gotail.org/core/versioning"
)

// StartAuditRetention deletes audit entries older than the retention window, at once and
// then daily until Close. Run calls it; an app that serves Handler itself must do so too.
func (a *App) StartAuditRetention() {
	days := a.cfg.AuditRetentionDays
	if days < 0 || a.cfg.DisableAudit {
		return // keeping everything, or nothing to keep
	}
	store := audit.NewStore(a.db)
	purge := func() {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		cutoff := time.Now().UTC().AddDate(0, 0, -days)
		n, err := store.PurgeBefore(ctx, cutoff)
		if err != nil {
			a.logger.Error("gotail: purging audit log", "error", err)
			return
		}
		if n > 0 {
			a.logger.Info("gotail: purged audit log", "entries", n, "older_than_days", days)
		}
	}

	// Not in the goroutine: callers may rely on the first pass being done.
	purge()

	a.stopAudit = make(chan struct{})
	stop := a.stopAudit
	go func() {
		ticker := time.NewTicker(24 * time.Hour)
		defer ticker.Stop()
		for {
			select {
			case <-stop:
				return
			case <-ticker.C:
				purge()
			}
		}
	}()
}

// PruneRevisions trims each page's and snippet's history to Config.RevisionMaxPerObject,
// keeping the newest. Run calls it at startup.
func (a *App) PruneRevisions() {
	maxPerObject := a.cfg.RevisionMaxPerObject
	if maxPerObject < 0 {
		return // told to keep everything
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	n, err := versioning.NewStore(a.db).PruneToMaxPerObject(ctx, maxPerObject)
	if err != nil {
		a.logger.Error("gotail: trimming revisions", "error", err)
		return
	}
	if n > 0 {
		a.logger.Info("gotail: trimmed revisions", "revisions", n, "kept_per_object", maxPerObject)
	}
}

func (a *App) pruneSessions() {
	n, err := a.sessions.PruneExpired()
	if err != nil {
		a.logger.Error("gotail: pruning sessions", "error", err)
		return
	}
	if n > 0 {
		a.logger.Info("gotail: pruned expired sessions", "sessions", n)
	}
}
