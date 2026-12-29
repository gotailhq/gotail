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

// recentlyEdited returns the five pages that were saved last.
func (s *Server) recentlyEdited(ctx context.Context) ([]editedPage, error) {
	var pages []page.BasePage
	if err := s.DB.WithContext(ctx).Where("latest_revision_id IS NOT NULL").Order("latest_revision_id DESC").Limit(5).Find(&pages).Error; err != nil {
		return nil, err
	}
	rows := make([]pageRow, len(pages))
	for i := range pages {
		rows[i] = s.rowOf(&pages[i])
	}
	if err := errors.Join(s.addReviews(ctx, rows), s.addSchedules(ctx, rows), s.addChanges(ctx, pages, rows)); err != nil {
		return nil, err
	}
	edited := make([]editedPage, len(rows))
	for i, row := range rows {
		edited[i] = editedPage{row, row.Changed.By, row.Changed.At}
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

// recentlyEditedEntries returns the five entries that were saved last, of whatever snippet type.
func (s *Server) recentlyEditedEntries(ctx context.Context) ([]editedEntry, error) {
	rows, saves, seen := []editedEntry{}, []versioning.Revision{}, map[string]bool{}
	const portion = 200
	for at := 0; at < 10*portion && len(rows) < 5; at += portion { // somebody may have saved one of them a hundred times
		var revs []versioning.Revision
		if err := s.DB.WithContext(ctx).Select("content_type", "object_id", "created_by", "created_at").
			Where("content_type LIKE ? AND NOT EXISTS (SELECT 1 FROM gotail_trash WHERE kind = gotail_revisions.content_type AND gotail_trash.object_id = gotail_revisions.object_id)", snippetContentType("%")).
			Order("created_at DESC, id DESC").Offset(at).Limit(portion).Find(&revs).Error; err != nil {
			return nil, err
		}
		for _, rev := range revs {
			table := strings.TrimPrefix(rev.ContentType, snippetContentType(""))
			url := fmt.Sprintf("/snippets/%s/%d", table, rev.ObjectID)
			reg, ok := snippet.LookupSnippet(table)
			if !ok || len(rows) == 5 || seen[url] {
				continue
			}
			seen[url] = true
			inst := reg.New()
			if err := lookup.First(s.DB.WithContext(ctx), inst, rev.ObjectID); errors.Is(err, gorm.ErrRecordNotFound) {
				continue
			} else if err != nil {
				return nil, err
			}
			rows = append(rows, editedEntry{Title: snippetTitle(reg, inst), URL: url, TypeLabel: reg.DisplayName, EditedAt: fmtTime(&rev.CreatedAt)})
			saves = append(saves, rev)
		}
		if len(revs) < portion {
			break
		}
	}
	authors, err := s.revisionAuthors(ctx, saves)
	for i, rev := range saves {
		rows[i].EditedBy = authors[rev.CreatedBy]
	}
	return rows, err
}
