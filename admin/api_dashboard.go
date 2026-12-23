package admin

import (
	"context"
	"net/http"
	"strings"

	"gorm.io/gorm"

	"github.com/gotailhq/gotail/core/media"
	"github.com/gotailhq/gotail/core/page"
	"github.com/gotailhq/gotail/core/rbac"
	"github.com/gotailhq/gotail/core/versioning"
)

// apiDashboard returns the counts and the recently edited pages, as far as the account may see.
func (s *Server) apiDashboard(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	out := H{}
	counted := map[string]*gorm.DB{}
	if s.can(r, rbac.PermPageView) {
		counted["live_pages"] = s.db.Model(&page.BasePage{}).Where("live = ? AND path <> ?", true, page.RootPath)
		edited, err := s.recentlyEdited(ctx)
		if err != nil {
			s.fail(w, r, "reading the recently edited pages", err)
			return
		}
		out["edited"] = edited
	}
	if s.can(r, rbac.PermMediaView) {
		counted["images"] = s.db.Model(media.NewImage())
		counted["documents"] = s.db.Model(media.NewDocument())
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
	err := s.db.WithContext(ctx).Raw(strings.Join(parts, " UNION ALL "), args...).Scan(&rows).Error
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

// recentlyEdited returns the five pages that were saved last, out of the last 100 saves.
func (s *Server) recentlyEdited(ctx context.Context) ([]editedPage, error) {
	var revs []versioning.Revision
	if err := s.db.WithContext(ctx).Select("object_id", "created_by", "created_at").
		Where("content_type NOT LIKE ?", "snippet:%").
		Order("created_at DESC, id DESC").Limit(100).Find(&revs).Error; err != nil {
		return nil, err
	}
	ids := make([]uint, len(revs))
	for i, rev := range revs {
		ids[i] = rev.ObjectID
	}
	pages, err := s.pages.GetPages(ctx, ids)
	if err != nil {
		return nil, err
	}
	authors, err := s.revisionAuthors(ctx, revs)
	if err != nil {
		return nil, err
	}
	rows := []editedPage{}
	for _, rev := range revs {
		if p, ok := pages[rev.ObjectID]; ok && len(rows) < 5 {
			rows = append(rows, editedPage{rowOf(&p), authors[rev.CreatedBy], fmtTime(&rev.CreatedAt)})
			delete(pages, rev.ObjectID)
		}
	}
	return rows, nil
}
