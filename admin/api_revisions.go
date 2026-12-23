package admin

import (
	"cmp"
	"context"
	"encoding/json"
	"net/http"
	"strings"

	"github.com/gotailhq/gotail/core/auth"
	"github.com/gotailhq/gotail/core/page"
	"github.com/gotailhq/gotail/core/versioning"
	"github.com/gotailhq/gotail/internal/samejson"
)

// contentSnapshot builds a revision from form fields. Stream values are stored parsed, so
// that a diff can compare them block by block.
func contentSnapshot(fields []FieldView) map[string]interface{} {
	m := make(map[string]interface{}, len(fields))
	for _, f := range fields {
		if f.Kind == "stream" {
			obj := map[string]interface{}{"items": []interface{}{}}
			if f.Value != "" {
				var parsed map[string]interface{}
				if err := samejson.Decode([]byte(f.Value), &parsed); err == nil {
					obj = parsed
				}
			}
			m[f.Name] = obj
			continue
		}
		m[f.Name] = f.Value
	}
	return m
}

// snippetContentType is a snippet type's revision key, prefixed to tell it from a page's.
func snippetContentType(table string) string { return "snippet:" + table }

func (s *Server) restorePage(r *http.Request, obj page.PageInterface, data map[string]any) error {
	b := obj.GetBasePage()
	slug := b.Slug
	vals := snapshotStrings(data)
	// A revision without a title or slug keeps the page's current one.
	delete(vals, "title")
	delete(vals, "slug")
	if t, ok := data["title"].(string); ok && t != "" {
		vals["title"] = t
	}
	if sl, ok := data["slug"].(string); ok && sl != "" {
		vals["slug"] = sl
	}
	applyBaseFields(b, vals)

	if err := setFields(reflectValueOf(obj), vals, nil); err != nil {
		return err
	}
	if err := s.mayRename(r, b, slug); err != nil {
		return err
	}
	return s.pages.SavePage(r.Context(), obj)
}

// snapshotStrings turns a revision into the strings the edit form would have sent.
func snapshotStrings(data map[string]interface{}) map[string]string {
	vals := make(map[string]string, len(data))
	for name, raw := range data {
		switch x := raw.(type) {
		case nil:
			vals[name] = ""
		case string:
			vals[name] = x
		default:
			b, _ := json.Marshal(raw)
			vals[name] = string(b)
		}
	}
	return vals
}

// recordRevision adds a revision by the signed-in account and applies the revision limit.
// It only logs an error, because that must not fail the save that triggered it.
func (s *Server) recordRevision(ctx context.Context, contentType string, id uint, data map[string]interface{}, comment, status string) *versioning.Revision {
	rev, err := s.revisions.CreateRevision(ctx, contentType, id, data, accountID(ctx), comment, status)
	if err == nil && s.revisionMax > 0 {
		_, err = s.revisions.PruneObject(ctx, contentType, id, s.revisionMax)
	}
	if err != nil {
		s.logf("revisions of %s %d: %v", contentType, id, err)
	}
	return rev
}

func (s *Server) recordPageRevision(ctx context.Context, id uint, comment string) {
	_, obj, err := s.findPage(ctx, id)
	if err != nil {
		s.logf("recording a revision of page %d: %v", id, err)
		return
	}
	base, status := obj.GetBasePage(), pageStatus(obj.GetBasePage())
	if comment == "Unpublished" {
		status = "unpublished"
	}
	rev := s.recordRevision(ctx, base.ContentType, base.ID, contentSnapshot(pageFormFields(obj)), comment, status)
	if rev == nil {
		return
	}
	_ = s.db.WithContext(ctx).Model(&page.BasePage{}).Where("id = ?", base.ID).
		UpdateColumn("latest_revision_id", rev.ID).Error // the live page did not change
}

// markLatestRevisionPublished marks the newest revision as published, or records one when
// there is none, it tells of going offline, or code has changed the page since.
func (s *Server) markLatestRevisionPublished(ctx context.Context, obj page.PageInterface) {
	base := obj.GetBasePage()
	if base == nil {
		return
	}
	latest, err := s.revisions.LatestRevision(ctx, base.ContentType, base.ID)
	if err != nil || latest.Status == "unpublished" ||
		!s.revisionMatchesLatest(ctx, base.ContentType, base.ID, contentSnapshot(pageFormFields(obj))) {
		s.recordPageRevision(ctx, base.ID, "Published")
		return
	}
	_ = s.revisions.MarkPublished(ctx, latest.ID)
}

func (s *Server) revisionAuthors(ctx context.Context, revs []versioning.Revision) (map[uint]string, error) {
	ids := make([]uint, len(revs))
	for i, rev := range revs {
		ids[i] = rev.CreatedBy
	}
	return s.accountNames(ctx, ids)
}

// accountNames returns the names of accounts by id, or the address of one without a name.
func (s *Server) accountNames(ctx context.Context, ids []uint) (map[uint]string, error) {
	var users []struct {
		ID                         uint
		FirstName, LastName, Email string
	}
	err := s.db.WithContext(ctx).Model(auth.NewUser()).Where("id IN ?", ids).Find(&users).Error
	names := map[uint]string{}
	for _, u := range users {
		names[u.ID] = cmp.Or(strings.TrimSpace(u.FirstName+" "+u.LastName), u.Email)
	}
	return names, err
}
