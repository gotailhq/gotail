package admin

import (
	"context"
	"errors"
	"net/http"
	"slices"
	"strings"
	"time"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"gotail.org/core/hooks"
	"gotail.org/core/page"
	"gotail.org/core/rbac"
	"gotail.org/core/snippet"
	"gotail.org/internal/lookup"
	"gotail.org/internal/refusal"
	"gotail.org/internal/rowlock"
	"gotail.org/internal/trash"
)

// trashKind is one kind of things in the trash. perm is what one needs to delete them, and so
// to see them here.
type trashKind struct {
	Value string `json:"value"`
	Label string `json:"label"`
	one   string // the kind of a single thing
	perm  rbac.Perm
}

func allTrashKinds() (kinds []trashKind) {
	if page.AnyPageType() {
		kinds = append(kinds, trashKind{trash.Page, "Pages", "Page", rbac.PermPageDelete})
	}
	kinds = append(kinds, trashKind{trash.Image, "Images", "Image", rbac.PermMediaDelete}, trashKind{trash.Document, "Documents", "Document", rbac.PermMediaDelete})
	for _, reg := range snippet.AllSnippets() {
		kinds = append(kinds, trashKind{snippetContentType(reg.Proto.TableName()), reg.DisplayName, reg.DisplayName, rbac.PermSnippetDelete})
	}
	return kinds
}

// trashKinds returns the kinds that the account may delete.
func (s *Server) trashKinds(r *http.Request) []trashKind {
	return slices.DeleteFunc(allTrashKinds(), func(k trashKind) bool { return !s.can(r, k.perm) })
}

// trashDays is how long something can be restored: 0 when there is no trash, and -1 for no limit.
func (s *Server) trashDays() int {
	if !s.hasTrash {
		return 0
	}
	return max(s.TrashDays, -1)
}

// trashed returns the entry of what was just deleted, or 0 without a trash.
func (s *Server) trashed(ctx context.Context, kind string, id uint) uint {
	if !s.hasTrash {
		return 0
	}
	var entries []uint
	err := s.DB.WithContext(ctx).Model(&trash.Entry{}).Where("kind = ? AND object_id = ?", kind, id).Order("id DESC").Limit(1).Pluck("id", &entries).Error
	if err != nil {
		s.logf("looking into the trash: %v", err)
	}
	if len(entries) == 0 {
		return 0
	}
	return entries[0]
}

func (s *Server) answerDeleted(w http.ResponseWriter, r *http.Request, kind string, id uint) {
	if entry := s.trashed(r.Context(), kind, id); entry != 0 {
		writeJSON(w, http.StatusOK, H{"trashed": entry})
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

type trashRow struct {
	ID        uint   `json:"id"`
	Kind      string `json:"kind"`
	KindLabel string `json:"kind_label"`
	Type      string `json:"type,omitempty"` // of a page
	TypeLabel string `json:"type_label,omitempty"`
	Title     string `json:"title"`
	Below     int    `json:"below,omitempty"` // the pages that went with a page
	DeletedBy string `json:"deleted_by,omitempty"`
	DeletedAt string `json:"deleted_at"`
	Until     string `json:"until,omitempty"` // empty when it stays
	MayDelete bool   `json:"may_delete"`      // for good
}

// myTrash answers with an error when the account has nothing to do with the trash, or there is none.
func (s *Server) myTrash(w http.ResponseWriter, r *http.Request) ([]trashKind, bool) {
	if !s.hasTrash {
		apiError(w, http.StatusNotFound, "The trash bin is switched off.")
		return nil, false
	}
	kinds := s.trashKinds(r)
	if len(kinds) == 0 {
		s.refusePerm(w, r, rbac.PermPageDelete)
	}
	return kinds, len(kinds) > 0
}

func valuesOf(kinds []trashKind) (values []string) {
	for _, k := range kinds {
		values = append(values, k.Value)
	}
	return values
}

// mayDeleteForGood leaves out what was online, for an account that could not take it offline.
func (s *Server) mayDeleteForGood(r *http.Request, q *gorm.DB) *gorm.DB {
	if s.can(r, rbac.PermPageUnpublish) {
		return q
	}
	return q.Where("live = ?", false)
}

// apiTrashList takes q, kind, page and per_page. all is how much there is for the account, whatever
// the search. may_delete is how much of that apiTrashEmpty would take, up to the entry newest.
func (s *Server) apiTrashList(w http.ResponseWriter, r *http.Request) {
	kinds, ok := s.myTrash(w, r)
	if !ok {
		return
	}
	db, p := s.DB.WithContext(r.Context()), parseListPaging(r)
	var all int64
	var empty struct {
		Total  int64
		Newest uint
	}
	q := db.Model(&trash.Entry{}).Where("kind IN ?", valuesOf(kinds)).Session(&gorm.Session{})
	err := errors.Join(q.Count(&all).Error,
		s.mayDeleteForGood(r, q).Select("count(*) AS total, coalesce(max(id), 0) AS newest").Scan(&empty).Error)
	if err != nil {
		s.fail(w, r, "counting the trash", err)
		return
	}
	if kind := r.URL.Query().Get("kind"); kind != "" {
		q = q.Where("kind = ?", kind)
	}
	if p.Query != "" {
		q = q.Where(lookup.Contains(p.Query, "title"))
	}
	var total int64
	var entries []trash.Entry
	err = q.Session(&gorm.Session{}).Count(&total).Error
	if p.PerPage > 0 {
		q = q.Limit(p.PerPage).Offset((p.Page - 1) * p.PerPage)
	}
	if err == nil {
		err = q.Omit("data", "belongings").Order("deleted_at DESC, id DESC").Find(&entries).Error
	}
	accounts := make([]uint, len(entries))
	for i, e := range entries {
		accounts[i] = e.DeletedBy
	}
	names, namesErr := s.accountNames(r.Context(), accounts)
	if err := errors.Join(err, namesErr); err != nil {
		s.fail(w, r, "listing the trash", err)
		return
	}
	rows := make([]trashRow, len(entries))
	for i, e := range entries {
		rows[i] = trashRow{ID: e.ID, Kind: e.Kind, Title: e.Title, Type: e.Type, Below: e.Below, DeletedBy: names[e.DeletedBy], DeletedAt: fmtTime(&e.DeletedAt),
			MayDelete: !e.Live || s.can(r, rbac.PermPageUnpublish)}
		rows[i].KindLabel = kinds[slices.IndexFunc(kinds, func(k trashKind) bool { return k.Value == e.Kind })].one
		if e.Type != "" {
			rows[i].TypeLabel = page.TypeLabel(e.Type)
		}
		if s.TrashDays >= 0 {
			rows[i].Until = fmtTime(new(e.DeletedAt.Add(time.Duration(s.TrashDays) * 24 * time.Hour)))
		}
	}
	writeJSON(w, http.StatusOK, H{"rows": rows, "total": total, "page": p.Page, "per_page": effectivePerPage(p, int(total)),
		"kinds": kinds, "all": all, "may_delete": empty.Total, "newest": empty.Newest})
}

// loadTrashed loads the entry in the route without its rows, or answers with an error.
func (s *Server) loadTrashed(w http.ResponseWriter, r *http.Request) (*trash.Entry, bool) {
	if _, ok := s.myTrash(w, r); !ok {
		return nil, false
	}
	id, ok := routeID(w, r, "trash")
	if !ok {
		return nil, false
	}
	var e trash.Entry
	err := lookup.First(s.DB.WithContext(r.Context()).Omit("data", "belongings"), &e, id)
	kinds := allTrashKinds()
	i := slices.IndexFunc(kinds, func(k trashKind) bool { return k.Value == e.Kind })
	if notFound(err) || err == nil && i < 0 {
		apiError(w, http.StatusNotFound, "This is not in the trash bin any more.")
		return nil, false
	}
	if err != nil {
		s.fail(w, r, "looking into the trash", err)
		return nil, false
	}
	if !s.can(r, kinds[i].perm) {
		s.refusePerm(w, r, kinds[i].perm)
		return nil, false
	}
	kind, name := e.Kind, e.Title
	if reg, isSnippet := trashedSnippet(e.Kind); isSnippet {
		kind, name = "snippet", strings.TrimSuffix(reg.DisplayName+": "+name, ": ")
	}
	auditObject(r, kind, e.ObjectID, name)
	if st := auditStateOf(r); st != nil {
		if st.objectType = kind; kind == trash.Image {
			st.objectType = "media"
		}
	}
	return &e, true
}

func trashedSnippet(kind string) (*snippet.Registration, bool) {
	table, isSnippet := strings.CutPrefix(kind, snippetContentType(""))
	if !isSnippet {
		return nil, false
	}
	return snippet.LookupSnippet(table)
}

// apiTrashRestore brings one thing back. A page can go below another parent, where 0 is the top
// level. The answer says where it is, and what is not as before.
func (s *Server) apiTrashRestore(w http.ResponseWriter, r *http.Request) {
	e, ok := s.loadTrashed(w, r)
	if !ok {
		return
	}
	var in struct {
		Parent *uint `json:"parent"`
	}
	if !readJSON(w, r, &in) {
		return
	}
	ctx, id := r.Context(), idValue(&e.ObjectID)
	var out H
	var err error
	switch e.Kind {
	case trash.Page:
		out, err = s.restoreTrashedPage(r, e, in.Parent)
	case trash.Image:
		if err = s.Media.Restore(ctx, e.ID); err == nil {
			s.searchImage(ctx, e.ObjectID)
		}
		out = H{"url": "/media/" + id}
	case trash.Document:
		if err = s.Media.Restore(ctx, e.ID); err == nil {
			s.searchDocument(ctx, e.ObjectID)
		}
		out = H{"url": "/documents/" + id}
	default:
		reg, _ := trashedSnippet(e.Kind)
		err = s.restoreTrashedSnippet(ctx, reg, e)
		out = H{"url": "/snippets/" + reg.Proto.TableName() + "/" + id}
	}
	if err != nil {
		s.saveError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) restoreTrashedPage(r *http.Request, e *trash.Entry, parent *uint) (H, error) {
	ctx := r.Context()
	var under *page.BasePage
	var err error
	if parent != nil && *parent == 0 {
		under, err = s.Pages.EnsureAbstractRoot(ctx)
	} else if parent != nil {
		under, err = s.Pages.GetPage(ctx, *parent)
	}
	if err != nil {
		return nil, err
	}
	if under != nil && under.ID != e.ParentID && !s.can(r, rbac.PermPageMove) {
		if _, err := s.Pages.GetPage(ctx, e.ParentID); err == nil {
			return nil, refusal.New("Your group may not move pages, so this one can only go back to where it was.")
		}
	}
	back, err := s.Pages.RestorePage(ctx, e.ID, under, s.can(r, rbac.PermPagePublish))
	if err != nil {
		return nil, err
	}
	for _, id := range back.Drafts {
		s.recordPageRevision(ctx, id, "Unpublished")
	}
	out := H{"url": "/pages/" + idValue(&e.ObjectID), "is_draft": len(back.Drafts) > 0}
	if back.IsRenamed {
		out["slug"] = back.Page.Slug
	}
	return out, nil
}

func (s *Server) restoreTrashedSnippet(ctx context.Context, reg *snippet.Registration, e *trash.Entry) error {
	err := s.DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		taken, err := trash.Take(tx, e.ID)
		if err != nil {
			return err
		}
		if err := taken.Data[0].Write(tx, reg.New(), "entry"); err != nil {
			return err
		}
		taken.WriteBelongings(tx)
		return nil
	})
	if err != nil {
		return err
	}
	inst, err := s.snippetInstance(ctx, reg, e.ObjectID)
	if err != nil {
		return err
	}
	s.searchSnippet(ctx, reg.Proto.TableName(), e.ObjectID)
	hooks.Fire(ctx, hooks.HookAfterSave, inst)
	return nil
}

// deleteSnippet puts the snippet into the trash. Of two deletions at once the second finds nothing.
func (s *Server) deleteSnippet(ctx context.Context, reg *snippet.Registration, inst any) error {
	table, id := reg.Proto.TableName(), reg.ID(inst)
	return rowlock.ByID(s.DB.WithContext(ctx), reg.New(), id, func(tx *gorm.DB) error {
		row, err := trash.Read(tx.Model(reg.New()).Where(clause.Eq{Column: clause.PrimaryColumn, Value: id}))
		if err != nil {
			return err
		}
		if len(row.Rows) == 0 {
			return gorm.ErrRecordNotFound
		}
		e := trash.Entry{Kind: snippetContentType(table), ObjectID: id, Title: snippetTitle(reg, inst), Data: []trash.Table{row}}
		if err := trash.Put(ctx, tx, &e, s.hasTrash); err != nil {
			return err
		}
		if s.hasTrash {
			tx = tx.Unscoped() // a model may have a DeletedAt of its own
		}
		return tx.Delete(inst).Error
	})
}

func (s *Server) apiTrashDelete(w http.ResponseWriter, r *http.Request) {
	e, ok := s.loadTrashed(w, r)
	if !ok {
		return
	}
	if e.Live && !s.can(r, rbac.PermPageUnpublish) {
		s.saveError(w, r, refusal.New("“%s” or a page below it was published, and your group may not take it offline.", e.Title))
		return
	}
	if _, err := s.emptyTrash(r.Context(), func(q *gorm.DB) *gorm.DB { return q.Where("id = ?", e.ID) }); err != nil {
		s.fail(w, r, "deleting for good", err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// apiTrashEmpty deletes everything that the account may delete, up to the newest entry that it has
// seen: somebody else may have deleted something since.
func (s *Server) apiTrashEmpty(w http.ResponseWriter, r *http.Request) {
	kinds, ok := s.myTrash(w, r)
	if !ok {
		return
	}
	var in struct {
		Newest uint `json:"newest"`
	}
	if !readJSON(w, r, &in) {
		return
	}
	n, err := s.emptyTrash(r.Context(), func(q *gorm.DB) *gorm.DB {
		return s.mayDeleteForGood(r, q).Where("kind IN ? AND id <= ?", valuesOf(kinds), in.Newest)
	})
	Audit(r, "Emptied the trash bin", "deleted", n)
	if err != nil {
		s.fail(w, r, "emptying the trash", err)
		return
	}
	writeJSON(w, http.StatusOK, H{"deleted": n})
}

func (s *Server) emptyTrash(ctx context.Context, which func(q *gorm.DB) *gorm.DB) (int64, error) {
	return trash.Empty(ctx, s.DB, s.Media.Storage().Delete, which)
}
