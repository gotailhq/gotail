package admin

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"maps"
	"net/http"
	"reflect"
	"slices"
	"strings"
	"time"

	"gorm.io/gorm"

	"gotail.org/core/auth"
	"gotail.org/core/hooks"
	"gotail.org/core/page"
	"gotail.org/core/snippet"
	"gotail.org/core/versioning"
	"gotail.org/internal/formfield"
	"gotail.org/internal/instead"
	"gotail.org/internal/lookup"
	"gotail.org/internal/rowlock"
	"gotail.org/internal/samejson"
	"gotail.org/internal/sectionctx"
	"gotail.org/internal/txctx"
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

// Revisions keep a date with a time as time.RFC3339, because the server may be in another time zone by the next time. Those from before
// v0.1.3 have it as the edit form does, and are read as the time of the server.
var timeInForm = formfield.TimeLayouts["datetime"][0]

// rewriteTimes changes the layout of the fields of model with a date and a time. Another text stays as it is.
func rewriteTimes(model any, content map[string]any, from, to string) {
	for _, f := range formfield.Of(reflect.TypeOf(model).Elem()) {
		if controlOf(f) != kindTime || formfield.DateMode(f.Tag) != "datetime" {
			continue
		}
		text, _ := content[formfield.Name(f)].(string)
		if t, err := time.ParseInLocation(from, text, time.Local); err == nil {
			content[formfield.Name(f)] = t.Local().Format(to)
		}
	}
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

// recordRevision adds a revision by the signed-in account and applies the revision limit. It is a part of
// the transaction that changes the object, or a program that ends in between would leave a gap in the history.
func (s *Server) recordRevision(ctx context.Context, tx *gorm.DB, contentType string, id uint, model any, data map[string]any, comment, status string) (*versioning.Revision, error) {
	revisions, data := versioning.NewStore(tx), maps.Clone(data)
	rewriteTimes(model, data, timeInForm, time.RFC3339)
	rev, err := revisions.CreateRevision(ctx, contentType, id, data, accountID(ctx), comment, status)
	if err == nil {
		err = nameColumns(tx, rev, model, data)
	}
	if err == nil {
		_, err = revisions.PruneObject(ctx, contentType, id, s.RevisionMax)
	}
	return rev, err
}

// nameColumns notes the columns of the fields in data whose name leads to another one.
func nameColumns(tx *gorm.DB, rev *versioning.Revision, model any, data map[string]any) error {
	others := map[string]string{}
	for name, column := range columnsOf(tx, model) {
		if _, has := data[name]; has && rev.ColumnOf(name, tx.NamingStrategy) != column {
			others[name] = column
		}
	}
	if len(others) == 0 {
		return nil
	}
	raw, _ := json.Marshal(others)
	return tx.Model(rev).UpdateColumn("columns", versioning.Snapshot(raw)).Error
}

// columnsOf returns the columns of a model by the names that its fields have in a form.
func columnsOf(db *gorm.DB, model any) map[string]string {
	stmt, columns := &gorm.Statement{DB: db}, map[string]string{}
	if stmt.Parse(model) == nil {
		for _, f := range stmt.Schema.Fields {
			if f.DBName != "" {
				columns[formfield.Name(f.StructField)] = f.DBName
			}
		}
	}
	return columns
}

// recording returns the page store for a change that goes into the history of the page, as comment.
func (s *Server) recording(ctx context.Context, comment string) *page.Store {
	return s.Pages.Also(func(tx *gorm.DB, p page.PageInterface) error { return s.recordPageRevision(ctx, tx, p, comment) })
}

func (s *Server) recordPageRevision(ctx context.Context, tx *gorm.DB, p page.PageInterface, comment string) error {
	base, status := p.GetBasePage(), pageStatus(p.GetBasePage())
	if comment == "Unpublished" {
		status = "unpublished"
	}
	rev, err := s.recordRevision(ctx, tx, base.ContentType, base.ID, p, contentSnapshot(pageFormFields(p)), comment, status)
	if err != nil {
		return err
	}
	return instead.Own(tx).Model(&page.BasePage{}).Where("id = ?", base.ID).
		UpdateColumn("latest_revision_id", rev.ID).Error // the live page did not change
}

// publishing is recording for a page that goes online.
func (s *Server) publishing(ctx context.Context) *page.Store {
	return s.Pages.Also(func(tx *gorm.DB, p page.PageInterface) error { return s.recordPublished(ctx, tx, p, false) })
}

// Watch keeps the history right when code publishes a page, such as a handler of AfterSave, and locks out an account that nobody may use
// any more, until ctx ends.
func (s *Server) Watch(ctx context.Context) {
	hooks.AfterSave(func(of context.Context, u *auth.User) error {
		if ctx.Err() == nil && !u.IsActive {
			s.lockOut(of, u.ID)
		}
		return nil
	})
	hooks.AfterDelete(func(of context.Context, u *auth.User) error {
		if ctx.Err() == nil {
			s.lockOut(of, u.ID)
		}
		return nil
	})
	var online func(of context.Context, p *page.BasePage) error
	online = func(of context.Context, p *page.BasePage) error {
		if ctx.Err() != nil || sectionctx.IsBack(of) {
			return nil // the hooks outlive the app, and what comes back from the trash bin has its history already
		}
		db := txctx.From(of, s.DB)
		if step := sectionctx.Step(of, p); len(step) != 1 {
			return s.watchStep(of, db, step, online)
		}
		newest, err := versioning.NewStore(db).LatestRevision(of, p.ContentType, p.ID)
		if errors.Is(err, gorm.ErrRecordNotFound) || err == nil && newest.Status == "published" {
			return nil // nobody has edited it in the admin, or it was published there
		}
		if err != nil {
			return err
		}
		// Other handlers may have taken long, and somebody has taken it offline or deleted it since.
		return rowlock.ByID(db, &page.BasePage{}, p.ID, func(tx *gorm.DB) error {
			stored, err := page.NewStore(tx).GetPage(of, p.ID)
			if errors.Is(err, page.ErrNotFound) || err == nil && !stored.Live {
				return nil
			}
			if err != nil {
				return err
			}
			online, err := page.MaterializePage(of, tx, stored)
			if err != nil {
				return err
			}
			return s.recordPublished(of, tx, online, true)
		})
	}
	hooks.AfterPublish(online)
	hooks.AfterUpdate(online)
}

// watchStep calls online for the pages of a step that have a history. Of thousands that code has made, none may have one.
func (s *Server) watchStep(ctx context.Context, db *gorm.DB, step []*page.BasePage, online func(ctx context.Context, p *page.BasePage) error) error {
	var failed []error
	for some := range slices.Chunk(step, 1000) { // a statement holds a limited number of values
		byID := map[uint]*page.BasePage{}
		for _, p := range some {
			byID[p.ID] = p
		}
		var known []uint
		// One that was published last in the admin is right already.
		newest := db.Model(&versioning.Revision{}).Where("content_type = ? AND object_id IN ?", some[0].ContentType, slices.Collect(maps.Keys(byID))).
			Select("object_id, status, ROW_NUMBER() OVER (PARTITION BY object_id ORDER BY created_at DESC, id DESC) AS place")
		err := db.Table("(?) AS newest", newest).Where("place = 1 AND status <> ?", "published").Order("object_id").Pluck("object_id", &known).Error
		failed = append(failed, err)
		for _, id := range known {
			failed = append(failed, online(sectionctx.With(ctx, nil), byID[id]))
		}
	}
	return errors.Join(failed...)
}

// recordPublished marks the newest revision as published. It records one when that tells of going offline, or does not hold
// what is online now. What only code has written stays out, or a job would push the texts of the editors out of the history.
func (s *Server) recordPublished(ctx context.Context, tx *gorm.DB, p page.PageInterface, byCode bool) error {
	base := p.GetBasePage()
	content := contentSnapshot(pageFormFields(p))
	latest, err := latestWith(ctx, tx, base.ContentType, base.ID, p, content)
	if err == nil && latest == nil && byCode {
		latest, err = earlierWith(ctx, tx, base, p, content)
	}
	switch {
	case err != nil || latest == nil && byCode:
		return err
	case latest == nil || latest.Status == "unpublished":
		return s.recordPageRevision(ctx, tx, p, "Published")
	case latest.Status == "published":
		return nil
	}
	return versioning.NewStore(tx).MarkPublished(ctx, latest.ID)
}

// earlierWith looks for the draft that went online behind newer ones: code may have begun the next one in the same transaction. Nothing
// before the last time that the page went online can be it.
func earlierWith(ctx context.Context, tx *gorm.DB, base *page.BasePage, model any, data map[string]any) (*versioning.Revision, error) {
	var some []versioning.Revision
	err := tx.WithContext(ctx).Where("content_type = ? AND object_id = ?", base.ContentType, base.ID).Order("id DESC").Limit(10).Find(&some).Error
	for _, rev := range some {
		if rev.Status == "published" || rev.Status == "unpublished" {
			break
		}
		if holds(&rev, model, data) {
			return &rev, err
		}
	}
	return nil, err
}

// latestWith returns the newest revision if it holds this content already, or else nil.
func latestWith(ctx context.Context, tx *gorm.DB, contentType string, id uint, model any, data map[string]any) (*versioning.Revision, error) {
	latest, err := versioning.NewStore(tx).LatestRevision(ctx, contentType, id)
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if holds(latest, model, data) {
		return latest, nil
	}
	return nil, nil
}

// holds reports whether a revision has this content of model.
func holds(rev *versioning.Revision, model any, data map[string]any) bool {
	content, err := rev.Content()
	rewriteTimes(model, content, time.RFC3339, timeInForm)
	return err == nil && len(versioning.Diff(content, data)) == 0
}

// recordSnippetRevision stores a snippet as tx has it as a revision, unless the latest one is identical.
// The status is always "published": a snippet has no draft.
func (s *Server) recordSnippetRevision(ctx context.Context, tx *gorm.DB, reg *snippet.Registration, id uint, comment string) error {
	stored := reg.New()
	if err := lookup.First(tx, stored, id); err != nil {
		return err
	}
	contentType, data := snippetContentType(reg.Proto.TableName()), contentSnapshot(snippetFormFields(reg, stored))
	latest, err := latestWith(ctx, tx, contentType, id, stored, data)
	if err == nil && latest == nil {
		_, err = s.recordRevision(ctx, tx, contentType, id, stored, data, comment, "published")
	}
	return err
}

// restorePage returns the slug that the page keeps when another page has the one of that revision.
func (s *Server) restorePage(r *http.Request, obj page.PageInterface, data map[string]any, comment string) (keptSlug string, err error) {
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
	err = s.savePage(r.Context(), obj, comment, seen)
	if errors.Is(err, page.ErrSlugTaken) && b.Slug != slug {
		b.Slug = slug
		return slug, s.savePage(r.Context(), obj, comment, seen)
	}
	return "", err
}

func (s *Server) restoreSnippet(r *http.Request, reg *snippet.Registration, inst any, data map[string]any, comment string) error {
	read := versionOf(snippetFormFields(reg, inst))
	if err := setFields(inst, snapshotStrings(data), nil, toPublish); err != nil {
		return err
	}
	return s.saveSnippet(r, reg, inst, read, comment)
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
	ids, accounts := slices.Compact(slices.Sorted(slices.Values(ids))), map[uint]auth.User{}
	if ids = slices.DeleteFunc(ids, func(id uint) bool { return id == 0 }); len(ids) == 0 {
		return accounts, nil
	}
	var found []auth.User
	err := s.DB.WithContext(ctx).Model(auth.NewUser()).Where("id IN ?", ids).Find(&found).Error
	for _, account := range found {
		accounts[account.ID] = account
	}
	return accounts, err
}

// nameOf is the name of an account, or its address if it has none.
func nameOf(account auth.User) string {
	return cmp.Or(strings.TrimSpace(account.FirstName+" "+account.LastName), account.Email)
}
