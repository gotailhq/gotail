package admin

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"reflect"
	"strconv"
	"time"

	"gorm.io/gorm"

	"gotail.org/core/page"
	"gotail.org/core/versioning"
	"gotail.org/internal/formfield"
	"gotail.org/internal/samejson"
)

// history is what the screens about earlier versions need of a page or a snippet.
type history struct {
	contentType string
	id          uint
	title       string
	crumbs      []crumb
	live        bool
	model       any
	fields      []FieldView // of the content as it is now
	published   func() (map[string]any, error)
	restore     func(content map[string]any, comment string) (answer H, err error)
}

type historyOf func(w http.ResponseWriter, r *http.Request) (history, bool)

func (s *Server) pageHistory(w http.ResponseWriter, r *http.Request) (history, bool) {
	_, obj, ok := s.loadPage(w, r)
	if !ok {
		return history{}, false
	}
	ctx, p := r.Context(), obj.GetBasePage()
	crumbs, err := s.pageCrumbs(ctx, p)
	if err != nil {
		s.fail(w, r, "reading the pages above", err)
		return history{}, false
	}
	crumbs[len(crumbs)-1].URL = fmt.Sprintf("/pages/%d", p.ID)
	return history{
		contentType: p.ContentType,
		id:          p.ID,
		title:       p.Title,
		crumbs:      crumbs,
		live:        p.Live,
		model:       obj,
		fields:      pageFormFields(obj),
		published: func() (map[string]any, error) {
			if !p.Live {
				return nil, nil
			}
			online, err := s.Pages.GetMaterialized(ctx, p.ID)
			if errors.Is(err, page.ErrUnknownType) {
				online, err = obj, nil
			}
			if err != nil {
				return nil, err
			}
			return contentSnapshot(pageFormFields(online)), nil
		},
		restore: func(content map[string]any, comment string) (H, error) {
			keptSlug, err := s.restorePage(r, obj, content, comment)
			if err != nil {
				return nil, err
			}
			answer := H{}
			if keptSlug != "" {
				answer["kept_slug"] = keptSlug
			}
			return withUnscheduled(ctx, answer, unscheduledAt(obj)), nil
		},
	}, true
}

func (s *Server) snippetHistory(w http.ResponseWriter, r *http.Request) (history, bool) {
	reg, inst, ok := s.loadSnippet(w, r)
	if !ok {
		return history{}, false
	}
	table, id := reg.Proto.TableName(), reg.ID(inst)
	list, title := "/snippets/"+table, snippetTitle(reg, inst)
	crumbs := []crumb{{Label: reg.DisplayName, URL: list}, {Label: title, URL: fmt.Sprintf("%s/%d", list, id)}}
	if !reg.Meta.Direct {
		crumbs = append([]crumb{{Label: "Snippets", URL: "/snippets"}}, crumbs...)
	}
	fields := snippetFormFields(reg, inst)
	return history{
		contentType: snippetContentType(table),
		id:          id,
		title:       title,
		crumbs:      crumbs,
		live:        true,
		model:       inst,
		fields:      fields,
		published:   func() (map[string]any, error) { return contentSnapshot(fields), nil },
		restore: func(content map[string]any, comment string) (H, error) {
			return H{}, s.restoreSnippet(r, reg, inst, content, comment)
		},
	}, true
}

type revisionRow struct {
	ID        uint   `json:"id"`
	CreatedBy string `json:"created_by"`
	CreatedAt string `json:"created_at"`
	Status    string `json:"status"` // published | draft | published + draft | unpublished
	Comment   string `json:"comment,omitempty"`
}

// apiRevisions lists the revisions, newest first. It takes page and per_page.
func (s *Server) apiRevisions(of historyOf) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		h, ok := of(w, r)
		if !ok {
			return
		}
		ctx, p := r.Context(), parseListPaging(r)
		revs, total, err := s.revisions.ListRevisions(ctx, h.contentType, h.id, p.PerPage, (p.Page-1)*p.PerPage)
		if err != nil {
			s.fail(w, r, "listing revisions", err)
			return
		}
		authors, err := s.revisionAuthors(ctx, revs)
		if err != nil {
			s.fail(w, r, "reading the authors", err)
			return
		}
		rows := make([]revisionRow, len(revs))
		for i, rev := range revs {
			rows[i] = revisionRow{rev.ID, authors[rev.CreatedBy], fmtTime(&rev.CreatedAt), rev.Status, rev.Comment}
		}
		out := H{"title": h.title, "crumbs": h.crumbs, "rows": rows, "total": total, "page": p.Page, "per_page": effectivePerPage(p, total)}
		if s.RevisionMax > 0 {
			out["limit"] = s.RevisionMax
		}
		if h.live {
			online, err := s.revisions.LatestPublished(ctx, h.contentType, h.id)
			if err != nil {
				s.fail(w, r, "looking for the published revision", err)
				return
			}
			out["published_id"] = online
		}
		writeJSON(w, http.StatusOK, out)
	}
}

// revisionOf loads a revision, but only one of h: any other would be readable through it.
func (s *Server) revisionOf(ctx context.Context, h history, id uint) (*versioning.Revision, error) {
	rev, err := s.revisions.GetRevision(ctx, id)
	if err == nil && (rev.ContentType != h.contentType || rev.ObjectID != h.id) {
		return nil, gorm.ErrRecordNotFound
	}
	return rev, err
}

// contentOf decodes a revision, by the names that its fields have now, and with its lists and blocks as the form would show them: one value
// from before its field was a list is the first of the list, a text from before its field was a list of blocks is the first block, and a
// type that embeds Schema may bring older blocks up to date.
func (s *Server) contentOf(h history, rev *versioning.Revision) (map[string]any, error) {
	content, err := rev.Content()
	columns := columnsOf(s.DB, h.model)
	for was := range maps.Clone(content) {
		if _, isName := columns[was]; isName {
			continue
		}
		for name, column := range columns {
			if _, has := content[name]; !has && rev.ColumnOf(was, s.DB.NamingStrategy) == column {
				content[name] = content[was]
				delete(content, was)
				break
			}
		}
	}
	rewriteTimes(h.model, content, time.RFC3339, timeInForm)
	for _, f := range formfield.Of(reflect.TypeOf(h.model).Elem()) {
		name := formfield.Name(f)
		stored, ok := content[name]
		if text, isText := stored.(string); isText && formfield.IsList(f.Type) {
			if list := reflect.New(f.Type).Elem(); formfield.SetStored(list, text) == nil {
				content[name] = formfield.ListText(list)
			}
		}
		if !ok || controlOf(f) != kindStream {
			continue
		}
		raw, _ := json.Marshal(stored)
		stream := reflect.New(baseType(f.Type)).Interface()
		if json.Unmarshal(raw, stream) == nil {
			raw, _ = json.Marshal(stream)
			var blocks map[string]any
			_ = samejson.Decode(raw, &blocks)
			content[name] = blocks
		}
	}
	return content, err
}

// dropUnfit takes out what does not fit because its field has another type or limit now, and blocks of a type that is
// gone. A restore leaves such a field alone.
func (h history) dropUnfit(content map[string]any) {
	texts := snapshotStrings(content)
	for _, f := range formfield.Of(reflect.TypeOf(h.model).Elem()) {
		name, kind := formfield.Name(f), controlOf(f)
		text, has := texts[name]
		if !has {
			continue
		}
		if kind == kindStream {
			stream, known := reflect.New(baseType(f.Type)), map[string]any{}
			if json.Unmarshal([]byte(text), stream.Interface()) == nil && samejson.Decode(knownBlocks(stream), &known) == nil {
				content[name] = known
			}
			continue
		}
		fits := setValue(f, reflect.New(f.Type).Elem(), text, toPublish) == nil
		if _, wasBlocks := content[name].(map[string]any); wasBlocks {
			fits = false
		} else if kind == kindCheckbox && text != "" { // any other text would switch it off
			_, err := strconv.ParseBool(text)
			fits = err == nil
		}
		if !fits {
			delete(content, name)
		}
	}
}

// apiRevisionDiff compares ?from= with ?to=. Each is a revision, "current" for the content
// of the edit form, or "published". from may also be "previous": the revision before to.
func (s *Server) apiRevisionDiff(of historyOf) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		h, ok := of(w, r)
		if !ok {
			return
		}
		from, to := r.URL.Query().Get("from"), r.URL.Query().Get("to")
		restores := from == "current" || to == "current"
		var rev *versioning.Revision
		side := func(name string) (content map[string]any, err error) {
			switch {
			case name == "current":
				return contentSnapshot(h.fields), nil
			case name == "published":
				return h.published()
			case name == "previous" && rev != nil:
				rev, err = s.revisions.RevisionBefore(r.Context(), rev)
			default:
				rev, err = s.revisionOf(r.Context(), h, parseID(name))
			}
			if err != nil {
				return nil, err
			}
			if content, err = s.contentOf(h, rev); restores {
				h.dropUnfit(content)
			}
			return content, err
		}
		new, err := side(to)
		if err != nil {
			s.loadError(w, r, err, "version")
			return
		}
		old, err := side(from)
		if err != nil {
			s.loadError(w, r, err, "version")
			return
		}
		if rev != nil && restores {
			// A restore leaves alone what only one of them has.
			maps.DeleteFunc(old, func(name string, _ any) bool { _, both := new[name]; return !both })
			maps.DeleteFunc(new, func(name string, _ any) bool { _, both := old[name]; return !both })
		}
		writeJSON(w, http.StatusOK, H{"changes": s.changes(r, h.fields, old, new)})
	}
}

// apiRevisionRestore brings a revision back: as the draft of a page, which it does not
// publish, or as the content of a snippet.
func (s *Server) apiRevisionRestore(of historyOf) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		h, ok := of(w, r)
		if !ok {
			return
		}
		rev, err := s.revisionOf(r.Context(), h, parseID(r.PathValue("revId")))
		if err != nil {
			s.loadError(w, r, err, "version")
			return
		}
		content, err := s.contentOf(h, rev)
		if err != nil {
			s.fail(w, r, "reading a version", err)
			return
		}
		h.dropUnfit(content)
		answer, err := h.restore(content, fmt.Sprintf("Restored version #%d", rev.ID))
		if err != nil {
			s.saveError(w, r, err)
			return
		}
		answer["message"] = "Version restored"
		writeJSON(w, http.StatusOK, answer)
	}
}
