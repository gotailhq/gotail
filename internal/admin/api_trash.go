package admin

import (
	"context"
	"errors"
	"net/http"
	"slices"
	"strings"
	"time"

	"gorm.io/gorm"

	"gotail.org/core/page"
	"gotail.org/core/rbac"
	"gotail.org/core/snippet"
	"gotail.org/internal/lookup"
	"gotail.org/internal/refusal"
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

func (s *Server) allTrashKinds() (kinds []trashKind) {
	if page.AnyPageType() {
		kinds = append(kinds, trashKind{trash.Page, "Pages", "Page", rbac.PermPageDelete})
	}
	kinds = append(kinds, trashKind{trash.Image, "Images", "Image", rbac.PermMediaDelete}, trashKind{trash.Document, "Documents", "Document", rbac.PermMediaDelete})
	for _, reg := range snippet.AllSnippets() {
		if s.deletedAtOf(reg) != nil {
			kinds = append(kinds, trashKind{snippetContentType(reg.Proto.TableName()), reg.DisplayName, reg.DisplayName, rbac.PermSnippetDelete})
		}
	}
	return kinds
}

// trashKinds returns the kinds that the account may delete.
func (s *Server) trashKinds(r *http.Request) []trashKind {
	return slices.DeleteFunc(s.allTrashKinds(), func(k trashKind) bool { return !s.can(r, k.perm) })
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

// goneError is loadError for what may be in the trash bin. Whoever may restore it gets its entry there, for the button in a form with unsaved
// edits.
func (s *Server) goneError(w http.ResponseWriter, r *http.Request, err error, what, kind string, id uint) {
	if notFound(err) && slices.ContainsFunc(s.trashKinds(r), func(k trashKind) bool { return k.Value == kind }) {
		if entry := s.trashed(r.Context(), kind, id); entry != 0 {
			writeJSON(w, http.StatusNotFound, H{"error": "This " + what + " no longer exists.", "trashed": entry})
			return
		}
	}
	s.loadError(w, r, err, what)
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
	if err := s.noteDeleted(r.Context()); err != nil {
		s.fail(w, r, "listing the trash", err)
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
		err = q.Order("deleted_at DESC, id DESC").Find(&entries).Error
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

// loadTrashed loads the entry in the route, or answers with an error.
func (s *Server) loadTrashed(w http.ResponseWriter, r *http.Request) (*trash.Entry, bool) {
	if _, ok := s.myTrash(w, r); !ok {
		return nil, false
	}
	id, ok := routeID(w, r, "trash")
	if !ok {
		return nil, false
	}
	var e trash.Entry
	err := lookup.First(s.DB.WithContext(r.Context()), &e, id)
	kinds := s.allTrashKinds()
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
	if !s.readJSON(w, r, &in) {
		return
	}
	ctx, id := r.Context(), idValue(&e.ObjectID)
	var out H
	var err error
	switch e.Kind {
	case trash.Page:
		out, err = s.restoreTrashedPage(r, e, in.Parent)
	case trash.Image:
		out, err = H{"url": "/media/" + id}, s.Media.Restore(ctx, e.ID)
	case trash.Document:
		out, err = H{"url": "/documents/" + id}, s.Media.Restore(ctx, e.ID)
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
	back, err := s.recording(ctx, "Unpublished").RestorePage(ctx, e.ID, under, s.can(r, rbac.PermPagePublish))
	if err != nil {
		return nil, err
	}
	out := H{"url": "/pages/" + idValue(&e.ObjectID), "is_draft": len(back.Drafts) > 0}
	if back.IsRenamed {
		out["slug"] = back.Page.Slug
	}
	if back.DraftSlug != "" {
		out["draft_slug"] = back.DraftSlug
	}
	below := 0
	for _, missed := range back.Missed {
		if missed.PageID == e.ObjectID {
			out["unscheduled"] = fmtTime(&missed.At)
			auditAlso(ctx, ", after its time to go live on "+fmtTime(&missed.At))
		} else {
			below++
		}
	}
	out["missed_below"] = below
	return out, nil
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
	if _, err := s.EmptyTrash(r.Context(), func(q *gorm.DB) *gorm.DB { return q.Where("id = ?", e.ID) }); err != nil {
		s.keptError(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// keptError says what is still in the trash bin, and why. The table of a project may refer to a page and not let it go.
func (s *Server) keptError(w http.ResponseWriter, r *http.Request, err error) {
	var kept *trash.Kept
	if errors.As(err, &kept) {
		if status, _ := s.refusedByDatabase(http.MethodDelete, kept.Err); status == http.StatusConflict {
			s.logFailure(r, "deleting for good", err)
			apiError(w, status, "“"+kept.Title+"” stays in the trash bin, because something else still uses it.")
			return
		}
	}
	s.fail(w, r, "deleting for good", err)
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
	if !s.readJSON(w, r, &in) {
		return
	}
	n, err := s.EmptyTrash(r.Context(), func(q *gorm.DB) *gorm.DB {
		return s.mayDeleteForGood(r, q).Where("kind IN ? AND id <= ?", valuesOf(kinds), in.Newest)
	})
	Audit(r, "Emptied the trash bin", "deleted", n)
	if err != nil {
		s.keptError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, H{"deleted": n})
}
