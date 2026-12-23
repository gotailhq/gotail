package admin

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"slices"
	"strconv"

	"github.com/gotailhq/gotail/core/versioning"
)

// Several people may have the same page or snippet open. The answers with its content name
// a version, and a request about another one, as in ?version=, is refused.

var errOutdated = errors.New("admin: the content has changed since it was read")

func versionOf(fields []FieldView) string {
	content, _ := json.Marshal(contentSnapshot(fields))
	sum := sha256.Sum256(content)
	return hex.EncodeToString(sum[:8])
}

func unchanged(r *http.Request, stored []FieldView) error {
	if version := r.URL.Query().Get("version"); version != "" && version != versionOf(stored) {
		return errOutdated
	}
	return nil
}

type lastChange struct {
	By  string `json:"by"`
	At  string `json:"at"`
	Own bool   `json:"own"` // by the signed-in account
}

// lastChangeOf tells who changed the content last, or nil when that was no account.
func (s *Server) lastChangeOf(ctx context.Context, contentType string, id uint) (*lastChange, error) {
	var found []versioning.Revision
	err := s.db.WithContext(ctx).Select("created_by", "created_at").
		Where("content_type = ? AND object_id = ? AND comment NOT IN ?", contentType, id, []string{"Published", "Unpublished"}).
		Order("created_at DESC, id DESC").Limit(1).Find(&found).Error
	if err != nil || len(found) == 0 {
		return nil, err
	}
	names, err := s.revisionAuthors(ctx, found)
	last := found[0]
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
		if !readJSON(w, r, &vals) {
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
