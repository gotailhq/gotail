package admin

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"

	"gorm.io/gorm"

	"gotail.org/core/media"
	"gotail.org/core/page"
	"gotail.org/core/rbac"
	"gotail.org/core/snippet"
	"gotail.org/core/versioning"
	"gotail.org/internal/lookup"
)

// apiDashboard returns the counts and the recently edited pages, as far as the account may see.
// Superusers also hear of a newer GoTail: nobody else can do anything about it.
func (s *Server) apiDashboard(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	out := H{}
	counted := map[string]*gorm.DB{}
	if !page.AnyPageType() && s.can(r, rbac.PermSnippetView) {
		edited, err := s.recentlyEditedEntries(ctx)
		if err != nil {
			s.fail(w, r, "reading the recently edited entries", err)
			return
		}
		out["edited_entries"] = edited
	}
	if page.AnyPageType() && s.can(r, rbac.PermPageView) {
		counted["live_pages"] = s.DB.Model(&page.BasePage{}).Where("live = ? AND path <> ?", true, page.RootPath)
		edited, err := s.recentlyEdited(ctx)
		if err != nil {
			s.fail(w, r, "reading the recently edited pages", err)
			return
		}
		out["edited"] = edited
		if out["scheduled"], err = s.scheduledPages(ctx); err != nil {
			s.fail(w, r, "reading what goes live next", err)
			return
		}
	}
	if s.can(r, rbac.PermMediaView) {
		counted["images"] = s.DB.Model(media.NewImage())
		counted["documents"] = s.DB.Model(media.NewDocument())
	}
	if newer := s.Updates.Newer(); newer != "" && s.isSuperuserCaller(r) {
		out["update"] = H{"version": newer, "running": s.Version}
	}
	totals, err := s.counts(ctx, counted)
	if err != nil {
		s.fail(w, r, "counting", err)
		return
	}
	for name, total := range totals {
		out[name] = total
	}
	writeJSON(w, http.StatusOK, out)
}

// counts counts the rows of every query with one statement.
func (s *Server) counts(ctx context.Context, queries map[string]*gorm.DB) (map[string]int64, error) {
	var parts []string
	var args []any
	for name, q := range queries {
		parts = append(parts, "SELECT ? AS name, (?) AS total")
		args = append(args, name, q.WithContext(ctx).Select("count(*)"))
	}
	totals := map[string]int64{}
	if len(parts) == 0 {
		return totals, nil
	}
	var rows []struct {
		Name  string
		Total int64
	}
	err := s.DB.WithContext(ctx).Raw(strings.Join(parts, " UNION ALL "), args...).Scan(&rows).Error
	for _, row := range rows {
		totals[row.Name] = row.Total
	}
	return totals, err
}

type editedPage struct {
	pageRow
	EditedBy string `json:"edited_by"`
	EditedAt string `json:"edited_at"`
}

func (s *Server) lastSaves(ctx context.Context, contentTypes string) ([]versioning.Revision, map[uint]string, error) {
	var revs []versioning.Revision
	if err := s.DB.WithContext(ctx).Select("content_type", "object_id", "created_by", "created_at").
		Where("content_type "+contentTypes+" ?", snippetContentType("%")).
		Order("created_at DESC, id DESC").Limit(100).Find(&revs).Error; err != nil {
		return nil, nil, err
	}
	authors, err := s.revisionAuthors(ctx, revs)
	return revs, authors, err
}

// recentlyEdited returns the five pages that were saved last.
func (s *Server) recentlyEdited(ctx context.Context) ([]editedPage, error) {
	revs, authors, err := s.lastSaves(ctx, "NOT LIKE")
	if err != nil {
		return nil, err
	}
	ids := make([]uint, len(revs))
	for i, rev := range revs {
		ids[i] = rev.ObjectID
	}
	pages, err := s.Pages.GetPages(ctx, ids)
	if err != nil {
		return nil, err
	}
	rows, saves := []pageRow{}, []versioning.Revision{}
	for _, rev := range revs {
		if p, ok := pages[rev.ObjectID]; ok && len(rows) < 5 {
			rows, saves = append(rows, s.rowOf(&p)), append(saves, rev)
			delete(pages, rev.ObjectID)
		}
	}
	if err := errors.Join(s.addReviews(ctx, rows), s.addSchedules(ctx, rows)); err != nil {
		return nil, err
	}
	edited := make([]editedPage, len(rows))
	for i, row := range rows {
		edited[i] = editedPage{row, authors[saves[i].CreatedBy], fmtTime(&saves[i].CreatedAt)}
	}
	return edited, nil
}

type editedEntry struct {
	Title     string `json:"title"`
	URL       string `json:"url"`
	TypeLabel string `json:"type_label"`
	EditedBy  string `json:"edited_by"`
	EditedAt  string `json:"edited_at"`
}

func (s *Server) recentlyEditedEntries(ctx context.Context) ([]editedEntry, error) {
	revs, authors, err := s.lastSaves(ctx, "LIKE")
	if err != nil {
		return nil, err
	}
	rows, seen := []editedEntry{}, map[string]bool{}
	for _, rev := range revs {
		table := strings.TrimPrefix(rev.ContentType, snippetContentType(""))
		url := fmt.Sprintf("/snippets/%s/%d", table, rev.ObjectID)
		reg, ok := snippet.LookupSnippet(table)
		if !ok || seen[url] || len(rows) == 5 {
			continue
		}
		seen[url] = true
		inst := reg.New()
		if err := lookup.First(s.DB.WithContext(ctx), inst, rev.ObjectID); errors.Is(err, gorm.ErrRecordNotFound) {
			continue
		} else if err != nil {
			return nil, err
		}
		rows = append(rows, editedEntry{snippetTitle(reg, inst), url, reg.DisplayName, authors[rev.CreatedBy], fmtTime(&rev.CreatedAt)})
	}
	return rows, nil
}
