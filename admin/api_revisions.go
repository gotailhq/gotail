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

// contentSnapshot builds the revision payload from a form field list: the
// editable fields keyed by name. Stream values are stored as their parsed
// object ({"items":[...]}) so diffs can compare block by block; every other
// kind keeps its scalar form. Both snapshot creation and live comparison use
// this helper, so the two sides always share one shape.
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

// snippetContentType is the revision key of a snippet type: its table name,
// namespaced so it can never collide with a page type's content type (those are
// "models.ArticlePage" style). It is what tells a snippet revision from a page
// revision everywhere the history is read.
func snippetContentType(table string) string { return "snippet:" + table }

// snippetTableFromContentType reports the table a revision key belongs to, and
// whether the key is a snippet at all.
func snippetTableFromContentType(contentType string) (string, bool) {
	table, ok := strings.CutPrefix(contentType, "snippet:")
	return table, ok && table != ""
}

// liveReader answers CompareWithLive for any content type: snippets read their
// own row, everything else is a page.
func (s *Server) liveReader(ctx context.Context, contentType string, objectID uint) (map[string]interface{}, error) {
	if table, ok := snippetTableFromContentType(contentType); ok {
		return s.snippetLiveReader(ctx, table, objectID)
	}
	return s.pageLiveReader(ctx, contentType, objectID)
}

// liveWriter applies a restored snapshot for any content type.
func (s *Server) liveWriter(ctx context.Context, contentType string, objectID uint, data map[string]interface{}) error {
	if table, ok := snippetTableFromContentType(contentType); ok {
		return s.snippetRestoreWriter(ctx, table, objectID, data)
	}
	return s.pageRestoreWriter(ctx, contentType, objectID, data)
}

// pageLiveReader serializes the page's current content for CompareWithLive.
func (s *Server) pageLiveReader(ctx context.Context, contentType string, objectID uint) (map[string]interface{}, error) {
	var base page.BasePage
	if err := s.db.WithContext(ctx).First(&base, objectID).Error; err != nil {
		return nil, err
	}
	obj, err := page.MaterializePage(ctx, s.db, &base)
	if err != nil {
		return nil, err
	}
	return contentSnapshot(pageFormFields(obj)), nil
}

// pageRestoreWriter applies a revision snapshot to the page: editable fields
// are written back, then the page is saved and published, making this
// revision the live version.
func (s *Server) pageRestoreWriter(ctx context.Context, contentType string, objectID uint, data map[string]interface{}) error {
	var base page.BasePage
	if err := s.db.WithContext(ctx).First(&base, objectID).Error; err != nil {
		return err
	}
	obj, err := page.MaterializePage(ctx, s.db, &base)
	if err != nil {
		return err
	}
	b := obj.GetBasePage()
	vals := snapshotStrings(data)
	// Neither field may be emptied by a snapshot: a revision that predates them,
	// or one that carries an empty value, keeps whatever the page has now.
	delete(vals, "title")
	delete(vals, "slug")
	if t, ok := data["title"].(string); ok && t != "" {
		vals["title"] = t
	}
	if sl, ok := data["slug"].(string); ok && sl != "" {
		vals["slug"] = sl
	}
	applyBaseFields(b, vals)

	if err := applySnapshotValues(reflectValueOf(obj), data); err != nil {
		return err
	}

	if err := s.pages.SavePage(ctx, obj); err != nil {
		return err
	}
	return s.pages.Publish(ctx, obj)
}

// applySnapshotValues writes a revision snapshot back onto an object, field by
// field, using the same conversion the edit forms use — the snapshot is the form
// shape, so restoring is the reverse of saving. Fields the snapshot does not
// mention keep their current value, and embedded base structs are skipped: the
// caller handles those (pages do; snippets have none).
func applySnapshotValues(v reflect.Value, data map[string]interface{}) error {
	for i := 0; i < v.NumField(); i++ {
		f := v.Type().Field(i)
		if !f.IsExported() || f.Anonymous || skipFieldNames[f.Name] {
			continue
		}
		name := f.Name
		if tag := f.Tag.Get("json"); tag != "" && tag != "-" {
			name = tag
		}
		raw, ok := data[name]
		if !ok {
			continue
		}
		fv := v.Field(i)
		kind, _, _, _ := describeField(f, fv)
		str, err := snapshotValueToString(raw, kind)
		if err != nil {
			return fmt.Errorf("field %s: %w", f.Name, err)
		}
		var min, max *float64
		if kind == kindNumber || kind == kindFloat {
			min, max, _ = numberParams(f)
		}
		if err := setFieldValue(fv, kind, str, min, max); err != nil {
			return fmt.Errorf("field %s: %w", f.Name, err)
		}
	}
	return nil
}

// snapshotStrings flattens a stored revision snapshot into the string form the
// edit form's save path uses, so a restore can go through exactly the same
// writer. Snapshots are JSON: a checkbox arrives as a bool and an id as a
// number, both of which render as the strings a form would have posted.
func snapshotStrings(data map[string]interface{}) map[string]string {
	vals := make(map[string]string, len(data))
	for name, raw := range data {
		if s, err := snapshotValueToString(raw, kindString); err == nil {
			vals[name] = s
		}
	}
	return vals
}

// snapshotValueToString renders one snapshot value in the string form that
// setFieldValue expects for its field kind.
func snapshotValueToString(v any, kind fieldKind) (string, error) {
	switch x := v.(type) {
	case nil:
		return "", nil
	case string:
		return x, nil
	case bool:
		return strconv.FormatBool(x), nil
	case float64:
		if kind == kindNumber && x == float64(int64(x)) {
			return strconv.FormatInt(int64(x), 10), nil
		}
		return strconv.FormatFloat(x, 'f', -1, 64), nil
	default:
		b, err := json.Marshal(v)
		if err != nil {
			return "", err
		}
		return string(b), nil
	}
}

// recordPageRevision stores a revision of the page's current content, stamps
// its status (the page state at the moment the revision was made), and points
// BasePage.LatestRevisionID at it. Best-effort: a failure here must not fail
// the save/publish that triggered it.
func (s *Server) recordPageRevision(ctx context.Context, obj page.PageInterface, userID uint, comment, status string) {
	base := obj.GetBasePage()
	if base == nil {
		return
	}
	data := contentSnapshot(pageFormFields(obj))
	if err := s.revisions.CreateRevision(ctx, base.ContentType, base.ID, data, userID, comment); err != nil {
		return
	}
	list, err := s.revisions.ListRevisions(ctx, base.ContentType, base.ID)
	if err != nil || len(list) == 0 {
		return
	}
	id := list[0].ID
	_ = s.db.WithContext(ctx).Model(&versioning.Revision{}).Where("id = ?", id).
		Update("status", status).Error
	_ = s.db.WithContext(ctx).Model(&page.BasePage{}).Where("id = ?", base.ID).
		Update("latest_revision_id", &id).Error
}

// markLatestRevisionPublished flags the newest revision as the live version;
// when no revisions exist yet (page predates the feature) one is created from
// the current content and flagged.
func (s *Server) markLatestRevisionPublished(ctx context.Context, obj page.PageInterface) {
	base := obj.GetBasePage()
	if base == nil {
		return
	}
	list, err := s.revisions.ListRevisions(ctx, base.ContentType, base.ID)
	if err != nil || len(list) == 0 {
		s.recordPageRevision(ctx, obj, 0, "Published", "published")
		return
	}
	id := list[0].ID
	_ = s.revisions.MarkPublished(ctx, id)
	_ = s.db.WithContext(ctx).Model(&versioning.Revision{}).Where("id = ?", id).
		Update("status", "published").Error
}

// ---------------------------------------------------------------------------
// Endpoints
// ---------------------------------------------------------------------------

// revisionRow is one row of the revisions list.
type revisionRow struct {
	ID        uint   `json:"id"`
	CreatedBy string `json:"created_by"`
	CreatedAt string `json:"created_at"`
	Status    string `json:"status"` // published | draft | published + draft | unpublished
}

// revisionAuthorNames resolves the display names of several revision authors in
// one query, keyed by user id. A missing account is absent from the map, which
// callers read as an empty name.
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

// revisionAuthorName resolves the display name of one revision's author, for
// callers that have a single revision to show.
func (s *Server) revisionAuthorName(ctx context.Context, userID uint) string {
	return s.revisionAuthorNames(ctx, []uint{userID})[userID]
}

// revisionAuthorIDs collects the author ids of several revisions.
func revisionAuthorIDs(revs []versioning.Revision) []uint {
	out := make([]uint, 0, len(revs))
	for _, r := range revs {
		out = append(out, r.CreatedBy)
	}
	return out
}

// revisionDisplayStatus returns the status stored with a revision (the page
// state at the moment it was made). Rows created before the column existed
// fall back to their published flag.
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

// apiPageRevisionCompare diffs one revision against the page's current
// content (what would change if the revision were restored).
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

// apiPageRevisionRestore restores a revision: its content becomes the page's
// current version and is published.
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
		apiError(w, http.StatusInternalServerError, "restore: "+err.Error())
		return
	}
	id := rev.ID
	_ = s.db.WithContext(ctx).Model(&versioning.Revision{}).Where("id = ?", id).
		Update("status", "published").Error
	_ = s.db.WithContext(ctx).Model(&page.BasePage{}).Where("id = ?", base.ID).
		Update("latest_revision_id", &id).Error
	writeJSON(w, http.StatusOK, H{"message": "Revision restored and published"})
}
