package admin

import (
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"slices"
	"strconv"

	"gotail.org/core/page"
	"gotail.org/core/versioning"
)

// Several people may have the same page or snippet open. The answers with its content name
// a version, and a request about another one, as in ?version=, is refused. Also without that, a
// request changes only what it has read itself, or it would take back what somebody saves meanwhile.

var errOutdated = errors.New("admin: the content has changed since it was read")

func versionOf(fields []FieldView) string {
	content, _ := json.Marshal(contentSnapshot(fields))
	sum := sha256.Sum256(content)
	return hex.EncodeToString(sum[:8])
}

func unchanged(r *http.Request, read string, stored []FieldView) error {
	if now := versionOf(stored); now != read || now != cmp.Or(r.URL.Query().Get("version"), read) {
		return errOutdated
	}
	return nil
}

// asSeen is for a change of p, and comes before p gets other values.
func asSeen(r *http.Request, p page.PageInterface) page.Condition {
	read := versionOf(pageFormFields(p))
	return func(stored page.PageInterface) error { return unchanged(r, read, pageFormFields(stored)) }
}

type lastChange struct {
	By  string `json:"by"`
	At  string `json:"at"`
	Own bool   `json:"own"` // by the signed-in account
}

// lastChangeOf tells who made the content what it is, or nil when that was no account.
func (s *Server) lastChangeOf(ctx context.Context, contentType string, id uint, fields []FieldView) (*lastChange, error) {
	var found []versioning.Revision
	err := s.DB.WithContext(ctx).
		Where("content_type = ? AND object_id = ? AND comment NOT IN ?", contentType, id, []string{"Published", "Unpublished"}).
		Order("created_at DESC, id DESC").Limit(1).Find(&found).Error
	if err != nil || len(found) == 0 {
		return nil, err
	}
	last := found[0]
	if content, err := last.Content(); err != nil || len(versioning.Diff(content, contentSnapshot(fields))) > 0 {
		return nil, err
	}
	names, err := s.revisionAuthors(ctx, found)
	return &lastChange{names[last.CreatedBy], fmtTime(&last.CreatedAt), last.CreatedBy == accountID(ctx)}, err
}

// apiChangedSince compares the form values in the body with what is stored now.
func (s *Server) apiChangedSince(of historyOf) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if st := auditStateOf(r); st != nil {
			st.recorded = true // nothing to record: it only reads
		}
		h, ok := of(w, r)
		if !ok {
			return
		}
		var vals map[string]string
		if !s.readJSON(w, r, &vals) {
			return
		}
		old := slices.Clone(h.fields)
		for i, f := range old {
			old[i].Value = vals[f.Name]
			if f.Kind == "checkbox" {
				old[i].Value = strconv.FormatBool(ticked(vals[f.Name]))
			}
		}
		writeJSON(w, http.StatusOK, H{"changes": s.changes(r, h.fields, contentSnapshot(old), contentSnapshot(h.fields))})
	}
}
