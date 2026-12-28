package admin

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"

	"gotail.org/core/auth"
	"gotail.org/core/page"
	"gotail.org/core/snippet"
	"gotail.org/core/versioning"
	"gotail.org/internal/samejson"
)

// contentSnapshot builds a revision from form fields. Stream values are stored parsed, so
// that a diff can compare them block by block.
func contentSnapshot(fields []FieldView) map[string]any {
	m := make(map[string]any, len(fields))
	for _, f := range fields {
		if f.Kind == "stream" {
			obj := map[string]any{"items": []any{}}
			if f.Value != "" {
				var parsed map[string]any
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

// snapshotStrings turns a revision into the strings the edit form would have sent.
func snapshotStrings(data map[string]any) map[string]string {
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

// snippetContentType is a snippet type's revision key, prefixed to tell it from a page's.
func snippetContentType(table string) string { return "snippet:" + table }

// recordRevision adds a revision by the signed-in account and applies the revision limit.
// It only logs an error, because that must not fail the save that triggered it.
func (s *Server) recordRevision(ctx context.Context, contentType string, id uint, data map[string]any, comment, status string) *versioning.Revision {
	rev, err := s.revisions.CreateRevision(ctx, contentType, id, data, accountID(ctx), comment, status)
	if err == nil && s.RevisionMax > 0 {
		_, err = s.revisions.PruneObject(ctx, contentType, id, s.RevisionMax)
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
	_ = s.DB.WithContext(ctx).Model(&page.BasePage{}).Where("id = ?", base.ID).
		UpdateColumn("latest_revision_id", rev.ID).Error // the live page did not change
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
func (s *Server) revisionMatchesLatest(ctx context.Context, contentType string, id uint, data map[string]any) bool {
	latest, err := s.revisions.LatestRevision(ctx, contentType, id)
	if err != nil {
		return false
	}
	stored, err := latest.Content()
	return err == nil && len(versioning.Diff(stored, data)) == 0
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

// restorePage returns the slug that the page keeps when another page has the one of that revision.
func (s *Server) restorePage(r *http.Request, obj page.PageInterface, data map[string]any) (keptSlug string, err error) {
	b, seen := obj.GetBasePage(), asSeen(r, obj)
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

	if err := bindDraft(obj, vals); err != nil {
		return "", err
	}
	if err := s.mayRename(r, b, slug); err != nil {
		return "", err
	}
	err = s.savePage(r.Context(), obj, seen)
	if errors.Is(err, page.ErrSlugTaken) && b.Slug != slug {
		b.Slug = slug
		return slug, s.savePage(r.Context(), obj, seen)
	}
	return "", err
}

func (s *Server) restoreSnippet(r *http.Request, reg *snippet.Registration, inst any, data map[string]any) error {
	read := versionOf(snippetFormFields(reg, inst))
	if err := setFields(inst, snapshotStrings(data), nil, toPublish); err != nil {
		return err
	}
	return s.saveSnippet(r, reg, inst, read)
}

func (s *Server) revisionAuthors(ctx context.Context, revs []versioning.Revision) (map[uint]string, error) {
	ids := make([]uint, len(revs))
	for i, rev := range revs {
		ids[i] = rev.CreatedBy
	}
	return s.accountNames(ctx, ids)
}

func (s *Server) accountNames(ctx context.Context, ids []uint) (map[uint]string, error) {
	accounts, err := s.accountsOf(ctx, ids)
	names := map[uint]string{}
	for id, account := range accounts {
		names[id] = nameOf(account)
	}
	return names, err
}

func (s *Server) accountsOf(ctx context.Context, ids []uint) (map[uint]auth.User, error) {
	var found []auth.User
	err := s.DB.WithContext(ctx).Model(auth.NewUser()).Where("id IN ?", ids).Find(&found).Error
	accounts := map[uint]auth.User{}
	for _, account := range found {
		accounts[account.ID] = account
	}
	return accounts, err
}

// nameOf is the name of an account, or its address if it has none.
func nameOf(account auth.User) string {
	return cmp.Or(strings.TrimSpace(account.FirstName+" "+account.LastName), account.Email)
}
