package admin

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"reflect"
	"strconv"

	"github.com/gotailhq/gotail/core/snippet"
	"github.com/gotailhq/gotail/core/versioning"
)

// Snippet revisions: the history pages already had, for the other half of the
// content model. Everything underneath — the revisions table, the snapshot
// format, the field-level diffing, the restore — is core/versioning unchanged.
// What lives here is only what snippets need on top of it:
//
//   - a content type key, "snippet:<table>" (snippetContentType in api_revisions.go),
//     which is also what dispatches the live reader/writer to the snippet side;
//   - a reader and a writer for one snippet row;
//   - recording a revision whenever a snippet is created or saved;
//   - the four endpoints the revisions screen talks to.
//
// A snippet has no draft state: saving publishes. So every snippet revision is
// stamped "published", which is exactly what it was.

// sessionUserIDValue is the signed-in account's id, or 0 when there is no
// session — a revision recorded with 0 shows an empty author rather than
// failing.
func sessionUserIDValue(w http.ResponseWriter, r *http.Request) uint {
	if id := sessionUserID(r); id != nil {
		return *id
	}
	return 0
}

// snippetInstance loads one snippet row of a registered type.
func (s *Server) snippetInstance(ctx context.Context, reg *snippet.Registration, id uint) (reflect.Value, error) {
	inst := freshInstance(reg)
	if err := s.db.WithContext(ctx).First(inst.Interface(), id).Error; err != nil {
		return reflect.Value{}, err
	}
	return inst, nil
}

// snippetLiveReader serializes a snippet's current content for CompareWithLive.
// The shape is the one the edit form produces, so a diff of "revision vs now"
// compares like with like — the same contract pageLiveReader keeps.
func (s *Server) snippetLiveReader(ctx context.Context, table string, id uint) (map[string]interface{}, error) {
	reg, ok := snippet.LookupSnippet(table)
	if !ok {
		return nil, fmt.Errorf("unknown snippet type %q", table)
	}
	inst, err := s.snippetInstance(ctx, reg, id)
	if err != nil {
		return nil, err
	}
	return contentSnapshot(snippetFormFields(reg, inst)), nil
}

// snippetRestoreWriter applies a revision snapshot to a snippet: the row is
// rewritten in place, by the same field conversion the edit form uses. There is
// no publish step — the restored content is live as soon as it is stored.
func (s *Server) snippetRestoreWriter(ctx context.Context, table string, id uint, data map[string]interface{}) error {
	reg, ok := snippet.LookupSnippet(table)
	if !ok {
		return fmt.Errorf("unknown snippet type %q", table)
	}
	inst, err := s.snippetInstance(ctx, reg, id)
	if err != nil {
		return err
	}
	if err := applySnapshotValues(inst.Elem(), data); err != nil {
		return err
	}
	return s.db.WithContext(ctx).Save(inst.Interface()).Error
}

// recordSnippetRevision stores a revision of a snippet's current content.
// Best-effort, like the page version: a failure here must not fail the save that
// triggered it.
//
// Two differences from pages. An identical snapshot is skipped, because a
// snippet is saved by pressing Save and the history would otherwise fill with
// entries that changed nothing. And the status is always "published": a snippet
// edit takes effect immediately, so every revision was the live version.
func (s *Server) recordSnippetRevision(ctx context.Context, reg *snippet.Registration, inst reflect.Value, userID uint, comment string) {
	idVal := inst.Elem().FieldByName("ID")
	if !idVal.IsValid() {
		return
	}
	id := uint(idVal.Uint())
	if id == 0 {
		return
	}
	contentType := snippetContentType(reg.Proto.TableName())
	data := contentSnapshot(snippetFormFields(reg, inst))
	if s.revisionMatchesLatest(ctx, contentType, id, data) {
		return
	}
	if err := s.revisions.CreateRevision(ctx, contentType, id, data, userID, comment); err != nil {
		return
	}
	s.stampLatestRevision(ctx, contentType, id, "published")
	s.trimRevisions(ctx, contentType, id)
}

// revisionMatchesLatest reports whether the newest revision of an object already
// holds exactly this content. Both sides are normalized through a map first, so
// key order in the stored JSON cannot make equal content look different.
func (s *Server) revisionMatchesLatest(ctx context.Context, contentType string, id uint, data map[string]interface{}) bool {
	list, err := s.revisions.ListRevisions(ctx, contentType, id)
	if err != nil || len(list) == 0 {
		return false
	}
	var stored map[string]interface{}
	if err := json.Unmarshal(list[0].Data, &stored); err != nil {
		return false
	}
	a, errA := json.Marshal(stored)
	b, errB := json.Marshal(data)
	return errA == nil && errB == nil && string(a) == string(b)
}

// stampLatestRevision records the status of an object's newest revision.
func (s *Server) stampLatestRevision(ctx context.Context, contentType string, id uint, status string) {
	list, err := s.revisions.ListRevisions(ctx, contentType, id)
	if err != nil || len(list) == 0 {
		return
	}
	_ = s.db.WithContext(ctx).Model(&versioning.Revision{}).Where("id = ?", list[0].ID).
		Update("status", status).Error
}

// trimRevisions applies the configured per-object cap immediately, so an object
// saved in a loop stays bounded between the app's background passes rather than
// only after the next one.
func (s *Server) trimRevisions(ctx context.Context, contentType string, id uint) {
	if s.revisionMax <= 0 {
		return
	}
	_, _ = s.revisions.PruneObject(ctx, contentType, id, s.revisionMax)
}

// ---------------------------------------------------------------------------
// Endpoints
// ---------------------------------------------------------------------------

// loadSnippetTarget resolves :table and :id for the revision routes, answering
// 404 for an unknown type or a missing row.
func (s *Server) loadSnippetTarget(w http.ResponseWriter, r *http.Request) (*snippet.Registration, uint, bool) {
	reg, ok := s.snippetReg(w, r)
	if !ok {
		return nil, 0, false
	}
	id, err := strconv.Atoi(r.PathValue("id"))
	if err != nil || id == 0 {
		apiError(w, http.StatusBadRequest, "invalid snippet id")
		return nil, 0, false
	}
	var found int64
	err = s.db.WithContext(r.Context()).Model(reg.Proto).Where("id = ?", id).Count(&found).Error
	if err != nil {
		apiError(w, http.StatusInternalServerError, "looking up snippet: "+err.Error())
		return nil, 0, false
	}
	if found == 0 {
		apiError(w, http.StatusNotFound, "snippet not found")
		return nil, 0, false
	}
	return reg, uint(id), true
}

// snippetRevision loads a revision and checks it belongs to this snippet, which
// is what stops one snippet's history being read or restored through another's
// route.
func (s *Server) snippetRevision(w http.ResponseWriter, r *http.Request, contentType string, id uint, revID int) (*versioning.Revision, bool) {
	rev, err := s.revisions.GetRevision(r.Context(), uint(revID))
	if err != nil || rev.ContentType != contentType || rev.ObjectID != id {
		apiError(w, http.StatusBadRequest, "Revision does not belong to this snippet.")
		return nil, false
	}
	return rev, true
}

// apiSnippetRevisions lists a snippet's revisions, newest first.
func (s *Server) apiSnippetRevisions(w http.ResponseWriter, r *http.Request) {
	reg, id, ok := s.loadSnippetTarget(w, r)
	if !ok {
		return
	}
	ctx := r.Context()
	contentType := snippetContentType(reg.Proto.TableName())
	revs, err := s.revisions.ListRevisions(ctx, contentType, id)
	if err != nil {
		apiError(w, http.StatusInternalServerError, "listing revisions: "+err.Error())
		return
	}
	rows := make([]revisionRow, 0, len(revs))
	for _, r := range revs {
		rows = append(rows, revisionRow{
			ID:        r.ID,
			CreatedBy: s.revisionAuthorName(ctx, r.CreatedBy),
			CreatedAt: r.CreatedAt.UTC().Format("2006-01-02T15:04:05Z"),
			Status:    s.revisionDisplayStatus(r),
		})
	}
	// The newest revision is what the snippet currently holds.
	var latest uint
	if len(revs) > 0 {
		latest = revs[0].ID
	}
	writeJSON(w, http.StatusOK, H{
		"snippet_id":         id,
		"snippet_table":      reg.Proto.TableName(),
		"latest_revision_id": latest,
		"revisions":          rows,
	})
}

// apiSnippetRevisionDiff diffs two revisions of the same snippet.
func (s *Server) apiSnippetRevisionDiff(w http.ResponseWriter, r *http.Request) {
	reg, id, ok := s.loadSnippetTarget(w, r)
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
	contentType := snippetContentType(reg.Proto.TableName())
	for _, rid := range []int{fromID, toID} {
		if _, ok := s.snippetRevision(w, r, contentType, id, rid); !ok {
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

// apiSnippetRevisionCompare diffs one revision against the snippet's current
// content: what restoring it would change.
func (s *Server) apiSnippetRevisionCompare(w http.ResponseWriter, r *http.Request) {
	reg, id, ok := s.loadSnippetTarget(w, r)
	if !ok {
		return
	}
	revID, err := strconv.Atoi(r.PathValue("revId"))
	if err != nil || revID == 0 {
		apiError(w, http.StatusBadRequest, "invalid revision id")
		return
	}
	contentType := snippetContentType(reg.Proto.TableName())
	if _, ok := s.snippetRevision(w, r, contentType, id, revID); !ok {
		return
	}
	res, err := s.revisions.CompareWithLive(r.Context(), uint(revID))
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

// apiSnippetRevisionRestore makes a revision the snippet's current content
// again. Unlike a page there is nothing to publish: the row is the live one.
func (s *Server) apiSnippetRevisionRestore(w http.ResponseWriter, r *http.Request) {
	reg, id, ok := s.loadSnippetTarget(w, r)
	if !ok {
		return
	}
	revID, err := strconv.Atoi(r.PathValue("revId"))
	if err != nil || revID == 0 {
		apiError(w, http.StatusBadRequest, "invalid revision id")
		return
	}
	ctx := r.Context()
	contentType := snippetContentType(reg.Proto.TableName())
	rev, ok := s.snippetRevision(w, r, contentType, id, revID)
	if !ok {
		return
	}
	if err := s.revisions.RestoreRevision(ctx, uint(revID)); err != nil {
		apiError(w, http.StatusInternalServerError, "restore: "+err.Error())
		return
	}
	s.stampLatestRevision(ctx, contentType, id, "published")
	Audit(r, fmt.Sprintf("Restored revision #%d of %s #%d", rev.ID, reg.Proto.TableName(), id))
	writeJSON(w, http.StatusOK, H{"message": "Revision restored"})
}
