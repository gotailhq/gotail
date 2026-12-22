package admin

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"reflect"
	"strconv"
	"strings"

	"github.com/gotailhq/gotail/core/auth"
	"github.com/gotailhq/gotail/core/page"
	"github.com/gotailhq/gotail/core/versioning"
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
				if err := json.Unmarshal([]byte(f.Value), &parsed); err == nil {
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

// snippetTableFromContentType is the reverse, or false when the key is not a snippet's.
func snippetTableFromContentType(contentType string) (string, bool) {
	table, ok := strings.CutPrefix(contentType, "snippet:")
	return table, ok && table != ""
}

// liveReader returns the current content of a page or snippet, for CompareWithLive.
func (s *Server) liveReader(ctx context.Context, contentType string, objectID uint) (map[string]interface{}, error) {
	if table, ok := snippetTableFromContentType(contentType); ok {
		return s.snippetLiveReader(ctx, table, objectID)
	}
	return s.pageLiveReader(ctx, contentType, objectID)
}

// liveWriter applies a restored revision to a page or snippet.
func (s *Server) liveWriter(ctx context.Context, contentType string, objectID uint, data map[string]interface{}) error {
	if table, ok := snippetTableFromContentType(contentType); ok {
		return s.snippetRestoreWriter(ctx, table, objectID, data)
	}
	return s.pageRestoreWriter(ctx, contentType, objectID, data)
}

func (s *Server) pageLiveReader(ctx context.Context, contentType string, objectID uint) (map[string]interface{}, error) {
	obj, err := s.pages.GetDraft(ctx, objectID)
	if err != nil {
		return nil, err
	}
	return contentSnapshot(pageFormFields(obj)), nil
}

// pageRestoreWriter makes a revision snapshot the page's draft.
func (s *Server) pageRestoreWriter(ctx context.Context, contentType string, objectID uint, data map[string]interface{}) error {
	obj, err := s.pages.GetDraft(ctx, objectID)
	if err != nil {
		return err
	}
	b := obj.GetBasePage()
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

	return s.pages.SavePage(ctx, obj)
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

// recordPageRevision stores the page's current content as its latest revision.
func (s *Server) recordPageRevision(ctx context.Context, obj page.PageInterface, comment, status string) {
	base := obj.GetBasePage()
	if base == nil {
		return
	}
	rev := s.recordRevision(ctx, base.ContentType, base.ID, contentSnapshot(pageFormFields(obj)), comment, status)
	if rev == nil {
		return
	}
	_ = s.db.WithContext(ctx).Model(&page.BasePage{}).Where("id = ?", base.ID).
		Update("latest_revision_id", rev.ID).Error
}

// markLatestRevisionPublished marks the newest revision as published, or records one when
// the page has none.
func (s *Server) markLatestRevisionPublished(ctx context.Context, obj page.PageInterface) {
	base := obj.GetBasePage()
	if base == nil {
		return
	}
	latest, err := s.revisions.LatestRevision(ctx, base.ContentType, base.ID)
	if err != nil {
		s.recordPageRevision(ctx, obj, "Published", "published")
		return
	}
	_ = s.revisions.MarkPublished(ctx, latest.ID)
}

// revisionRow is one row of the revisions list.
type revisionRow struct {
	ID        uint   `json:"id"`
	CreatedBy string `json:"created_by"`
	CreatedAt string `json:"created_at"`
	Status    string `json:"status"` // published | draft | published + draft | unpublished
}

// revisionAuthorNames returns display names by account id, without deleted accounts.
func (s *Server) revisionAuthorNames(ctx context.Context, ids []uint) map[uint]string {
	out := make(map[uint]string, len(ids))
	wanted := make([]uint, 0, len(ids))
	seen := make(map[uint]bool, len(ids))
	for _, id := range ids {
		if id != 0 && !seen[id] {
			seen[id] = true
			wanted = append(wanted, id)
		}
	}
	if len(wanted) == 0 {
		return out
	}
	// The registered account model, so a project's own table resolves.
	proto := auth.NewUser()
	t := reflect.TypeOf(proto)
	if t.Kind() == reflect.Pointer {
		t = t.Elem()
	}
	slicePtr := reflect.New(reflect.SliceOf(t))
	if err := s.db.WithContext(ctx).Model(proto).Select("id", "first_name", "last_name", "email").
		Where("id IN ?", wanted).Find(slicePtr.Interface()).Error; err != nil {
		return out
	}
	slice := slicePtr.Elem()
	for i := 0; i < slice.Len(); i++ {
		e := slice.Index(i).Addr().Interface()
		u, ok := e.(auth.UserModel)
		if !ok {
			continue
		}
		name := strings.TrimSpace(u.Base().FirstName + " " + u.Base().LastName)
		if name == "" {
			name = u.Base().Email
		}
		out[u.Base().ID] = name
	}
	return out
}

// revisionAuthorName is revisionAuthorNames for one account.
func (s *Server) revisionAuthorName(ctx context.Context, userID uint) string {
	return s.revisionAuthorNames(ctx, []uint{userID})[userID]
}

func revisionAuthorIDs(revs []versioning.Revision) []uint {
	out := make([]uint, 0, len(revs))
	for _, r := range revs {
		out = append(out, r.CreatedBy)
	}
	return out
}

// revisionDisplayStatus returns the stored status. Older rows only have IsPublished.
func (s *Server) revisionDisplayStatus(r versioning.Revision) string {
	if r.Status != "" {
		return r.Status
	}
	if r.IsPublished {
		return "published"
	}
	return "draft"
}

// apiPageRevisions lists the page's revisions, newest first, with author names.
func (s *Server) apiPageRevisions(w http.ResponseWriter, r *http.Request) {
	base, _, ok := s.loadPage(w, r)
	if !ok {
		return
	}
	ctx := r.Context()
	revs, err := s.revisions.ListRevisions(ctx, base.ContentType, base.ID)
	if err != nil {
		apiError(w, http.StatusInternalServerError, "listing revisions: "+err.Error())
		return
	}
	rows := make([]revisionRow, 0, len(revs))
	authors := s.revisionAuthorNames(ctx, revisionAuthorIDs(revs))
	for _, r := range revs {
		rows = append(rows, revisionRow{
			ID:        r.ID,
			CreatedBy: authors[r.CreatedBy],
			CreatedAt: r.CreatedAt.UTC().Format("2006-01-02T15:04:05Z"),
			Status:    s.revisionDisplayStatus(r),
		})
	}
	writeJSON(w, http.StatusOK, H{"page_id": base.ID, "latest_revision_id": base.LatestRevisionID, "revisions": rows})
}

// apiPageRevisionDiff diffs two revisions of the same page (from = older side).
func (s *Server) apiPageRevisionDiff(w http.ResponseWriter, r *http.Request) {
	base, _, ok := s.loadPage(w, r)
	if !ok {
		return
	}
	fromID, err1 := strconv.Atoi(r.URL.Query().Get("from"))
	toID, err2 := strconv.Atoi(r.URL.Query().Get("to"))
	if err1 != nil || err2 != nil || fromID == 0 || toID == 0 {
		apiError(w, http.StatusBadRequest, "Query parameters 'from' and 'to' (revision ids) are required.")
		return
	}
	ctx := r.Context()
	for _, id := range []uint{uint(fromID), uint(toID)} {
		rev, err := s.revisions.GetRevision(ctx, id)
		if err != nil || rev.ContentType != base.ContentType || rev.ObjectID != base.ID {
			apiError(w, http.StatusBadRequest, "Revision does not belong to this page.")
			return
		}
	}
	diffs, err := s.revisions.DiffRevisions(ctx, uint(fromID), uint(toID))
	if err != nil {
		apiError(w, http.StatusInternalServerError, "diff: "+err.Error())
		return
	}
	fields := make([]H, 0, len(diffs))
	for _, d := range diffs {
		fields = append(fields, H{"field": d.Field, "status": d.Status, "old": d.Old, "new": d.New})
	}
	writeJSON(w, http.StatusOK, H{"from": fromID, "to": toID, "fields": fields})
}

// apiPageRevisionCompare diffs one revision against the page's current content.
func (s *Server) apiPageRevisionCompare(w http.ResponseWriter, r *http.Request) {
	base, _, ok := s.loadPage(w, r)
	if !ok {
		return
	}
	revID, err := strconv.Atoi(r.PathValue("revId"))
	if err != nil || revID == 0 {
		apiError(w, http.StatusBadRequest, "invalid revision id")
		return
	}
	ctx := r.Context()
	rev, err := s.revisions.GetRevision(ctx, uint(revID))
	if err != nil || rev.ContentType != base.ContentType || rev.ObjectID != base.ID {
		apiError(w, http.StatusBadRequest, "Revision does not belong to this page.")
		return
	}
	res, err := s.revisions.CompareWithLive(ctx, uint(revID))
	if err != nil {
		apiError(w, http.StatusInternalServerError, "compare: "+err.Error())
		return
	}
	fields := make([]H, 0, len(res.Fields))
	for _, d := range res.Fields {
		fields = append(fields, H{"field": d.Field, "status": d.Status, "old": d.Old, "new": d.New})
	}
	writeJSON(w, http.StatusOK, H{"revision_id": revID, "has_changes": res.HasChanges, "fields": fields})
}

// apiPageRevisionRestore makes a revision the page's draft. It does not publish: the route
// asks only for the permission to edit.
func (s *Server) apiPageRevisionRestore(w http.ResponseWriter, r *http.Request) {
	base, _, ok := s.loadPage(w, r)
	if !ok {
		return
	}
	revID, err := strconv.Atoi(r.PathValue("revId"))
	if err != nil || revID == 0 {
		apiError(w, http.StatusBadRequest, "invalid revision id")
		return
	}
	ctx := r.Context()
	rev, err := s.revisions.GetRevision(ctx, uint(revID))
	if err != nil || rev.ContentType != base.ContentType || rev.ObjectID != base.ID {
		apiError(w, http.StatusBadRequest, "Revision does not belong to this page.")
		return
	}
	if err := s.revisions.RestoreRevision(ctx, uint(revID)); err != nil {
		saveError(w, err, http.StatusInternalServerError)
		return
	}
	if _, obj, err := s.findPage(ctx, base.ID); err == nil {
		s.recordPageRevision(ctx, obj, fmt.Sprintf("Restored revision #%d", rev.ID), pageStatus(obj.GetBasePage()))
	}
	writeJSON(w, http.StatusOK, H{"message": "Revision restored as a draft"})
}
