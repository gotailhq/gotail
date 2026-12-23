package admin

import (
	"context"
	"encoding/json"
	"reflect"

	"github.com/gotailhq/gotail/core/auth"
	"github.com/gotailhq/gotail/core/snippet"
	"github.com/gotailhq/gotail/internal/lookup"
)

// accountID is the signed-in account's id, or 0 when there is no session.
func accountID(ctx context.Context) uint {
	if sess := auth.SessionFrom(ctx); sess != nil {
		return sess.UserID
	}
	return 0
}

// snippetInstance loads one snippet row of a registered type.
func (s *Server) snippetInstance(ctx context.Context, reg *snippet.Registration, id uint) (reflect.Value, error) {
	inst := freshInstance(reg)
	if err := lookup.First(s.db.WithContext(ctx), inst.Interface(), id); err != nil {
		return reflect.Value{}, err
	}
	return inst, nil
}

func (s *Server) restoreSnippet(ctx context.Context, reg *snippet.Registration, inst reflect.Value, data map[string]any) error {
	if err := setFields(inst, snapshotStrings(data), nil); err != nil {
		return err
	}
	return s.saveSnippet(ctx, reg, inst)
}

// recordSnippetRevision stores a snippet as the database has it as a revision, unless the
// latest one is identical. The status is always "published": a snippet has no draft.
func (s *Server) recordSnippetRevision(ctx context.Context, reg *snippet.Registration, id uint, comment string) {
	inst, err := s.snippetInstance(ctx, reg, id)
	if err != nil {
		s.logf("recording a revision of %s %d: %v", reg.Proto.TableName(), id, err)
		return
	}
	contentType, data := snippetContentType(reg.Proto.TableName()), contentSnapshot(snippetFormFields(reg, inst))
	if s.revisionMatchesLatest(ctx, contentType, id, data) {
		return
	}
	s.recordRevision(ctx, contentType, id, data, comment, "published")
}

// revisionMatchesLatest reports whether the newest revision already holds this content.
func (s *Server) revisionMatchesLatest(ctx context.Context, contentType string, id uint, data map[string]interface{}) bool {
	latest, err := s.revisions.LatestRevision(ctx, contentType, id)
	if err != nil {
		return false
	}
	var stored map[string]interface{}
	if err := json.Unmarshal(latest.Data, &stored); err != nil {
		return false
	}
	a, errA := json.Marshal(stored)
	b, errB := json.Marshal(data)
	return errA == nil && errB == nil && string(a) == string(b)
}
