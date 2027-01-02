package admin

import (
	"context"
	"errors"
	"net/http"
	"reflect"
	"slices"
	"strings"

	"gorm.io/gorm"

	"gotail.org/core/hooks"
	"gotail.org/core/snippet"
	"gotail.org/internal/formfield"
	"gotail.org/internal/lookup"
	"gotail.org/internal/registered"
	"gotail.org/internal/rowlock"
	"gotail.org/internal/usage"
)

func (s *Server) snippetReg(w http.ResponseWriter, r *http.Request) (*snippet.Registration, bool) {
	reg, ok := snippet.LookupSnippet(r.PathValue("table"))
	if !ok {
		apiError(w, http.StatusNotFound, "This kind of entry no longer exists.")
		return nil, false
	}
	return reg, true
}

// apiSnippetTypes lists the snippet types, and with ?counts=true how many entries each has.
func (s *Server) apiSnippetTypes(w http.ResponseWriter, r *http.Request) {
	types, counted := []typeEntry{}, map[string]*gorm.DB{}
	for _, reg := range snippet.AllSnippets() {
		types = append(types, typeEntry{
			Table:       reg.Proto.TableName(),
			DisplayName: reg.DisplayName,
			Description: reg.Meta.Description,
			Icon:        iconOf(reg.Meta.Icon, reg.Meta.DisableIcon),
			Direct:      reg.Meta.Direct,
			Pickable:    usage.HasPlaceFor(reg.Proto.TableName()),
			HasTrash:    s.deletedAtOf(reg) != nil,
		})
		counted[reg.Proto.TableName()] = s.DB.Model(reg.Proto)
	}
	if r.URL.Query().Get("counts") == "true" {
		totals, err := s.counts(r.Context(), counted)
		if err != nil {
			s.fail(w, r, "counting snippets", err)
			return
		}
		for i := range types {
			total := totals[types[i].Table]
			types[i].Count = &total
		}
	}
	writeJSON(w, http.StatusOK, H{"types": types})
}

// snippetFormFields builds the edit form. When the model declares EditFields, the form
// follows those panels and hides every other field. What GORM would not store is left out.
func snippetFormFields(reg *snippet.Registration, inst any) []FieldView {
	isNew := reg.ID(inst) == 0
	written := slices.DeleteFunc(modelFields(inst), func(f modelField) bool { return isNew && !f.inNew || !isNew && !f.inStored })
	fields := make([]FieldView, 0)
	for _, f := range written {
		fields = append(fields, f.FieldView)
	}
	groups := reg.EditFields()
	if len(groups) == 0 {
		return fields
	}
	fields = fields[:0:0]
	for _, g := range groups {
		for _, name := range g.Fields {
			if i := slices.IndexFunc(written, func(f modelField) bool { return f.Name == name || f.GoName == name }); i >= 0 {
				fv := written[i].FieldView
				fv.Group = g.Title
				fields = append(fields, fv)
			}
		}
	}
	return fields
}

// apiSnippetNewForm returns the form for a new snippet, with the declared defaults.
func (s *Server) apiSnippetNewForm(w http.ResponseWriter, r *http.Request) {
	reg, ok := s.snippetReg(w, r)
	if !ok {
		return
	}
	inst := reg.New()
	formfield.SetDefaults(inst, reg.Defaults())
	writeJSON(w, http.StatusOK, H{"type_name": reg.DisplayName, "fields": snippetFormFields(reg, inst)})
}

func (s *Server) apiSnippetGet(w http.ResponseWriter, r *http.Request) {
	reg, inst, ok := s.loadSnippet(w, r)
	if !ok {
		return
	}
	id, fields := reg.ID(inst), snippetFormFields(reg, inst)
	changed, err := s.lastChangeOf(r.Context(), snippetContentType(reg.Proto.TableName()), id, inst, fields)
	if err != nil {
		s.fail(w, r, "reading the last change", err)
		return
	}
	writeJSON(w, http.StatusOK, H{"id": id, "title": snippetTitle(reg, inst), "type_name": reg.DisplayName, "fields": fields, "version": versionOf(fields), "changed": changed})
}

func (s *Server) apiSnippetNew(w http.ResponseWriter, r *http.Request) {
	reg, ok := s.snippetReg(w, r)
	if !ok {
		return
	}
	inst := reg.New()
	var vals map[string]string
	if !s.readJSON(w, r, &vals) {
		return
	}
	s.referToImages(r, inst, vals)
	formfield.SetDefaults(inst, reg.Defaults())
	if err := bindForm(inst, vals, nil, false); err != nil {
		s.saveError(w, r, err)
		return
	}
	if err := s.saveSnippet(r, reg, inst, nil, "Created"); err != nil {
		s.saveError(w, r, err)
		return
	}
	auditObject(r, "snippet", reg.ID(inst), snippetName(reg, inst))
	writeJSON(w, http.StatusCreated, H{"id": reg.ID(inst)})
}

func (s *Server) loadSnippet(w http.ResponseWriter, r *http.Request) (*snippet.Registration, any, bool) {
	reg, ok := s.snippetReg(w, r)
	if !ok {
		return nil, nil, false
	}
	id, ok := routeID(w, r, "entry")
	if !ok {
		return nil, nil, false
	}
	inst, err := s.snippetInstance(r.Context(), reg, id)
	if err != nil {
		s.goneError(w, r, err, "entry", snippetContentType(reg.Proto.TableName()), id)
		return nil, nil, false
	}
	auditObject(r, "snippet", id, snippetName(reg, inst))
	return reg, inst, true
}

// snippetTitle is what the String method of an entry says, or the first column of the list.
func snippetTitle(reg *snippet.Registration, inst any) string {
	if name := reg.Name(inst); name != "" {
		return name
	}
	names := reg.ListFields()
	if len(names) == 0 {
		return ""
	}
	v := reflect.ValueOf(inst).Elem()
	f, _ := formfield.FindAny(v.Type(), names[0])
	return cellText(f, v.FieldByIndex(f.Index))
}

func snippetName(reg *snippet.Registration, inst any) string {
	return strings.TrimSuffix(reg.DisplayName+": "+snippetTitle(reg, inst), ": ")
}

// snippetAsSeen is asRead for a snippet.
func (s *Server) snippetAsSeen(r *http.Request, reg *snippet.Registration, inst any) func(stored any) error {
	return asRead(s.DB, r, inst, func(inst any) []FieldView { return snippetFormFields(reg, inst) })
}

// saveSnippet stores inst. A snippet that is there already needs seen, from snippetAsSeen.
func (s *Server) saveSnippet(r *http.Request, reg *snippet.Registration, inst any, seen func(stored any) error, comment string) error {
	ctx := r.Context()
	if err := hooks.Fire(ctx, hooks.HookBeforeSave, inst); err != nil {
		return err
	}
	db, id := registered.Asked(s.DB.WithContext(ctx)), reg.ID(inst)
	return rowlock.ByID(db, reg.New(), id, func(tx *gorm.DB) error {
		if id > 0 {
			stored := reg.New()
			if err := lookup.First(tx, stored, id); err != nil {
				return err
			}
			if err := seen(stored); err != nil {
				return err
			}
		} else if err := leaveNumbers(tx, reg, inst); err != nil {
			return err
		}
		if err := saveForm(tx, inst, "entry", id == 0); err != nil {
			return err
		}
		return s.recordSnippetRevision(ctx, tx, reg, reg.ID(inst), comment)
	})
}

// leaveNumbers gives a new entry another number than SQLite would, when code has deleted the last one: its history is still there. It happens
// in a table without AUTOINCREMENT, such as one from before GoTail.
func leaveNumbers(tx *gorm.DB, reg *snippet.Registration, inst any) error {
	if tx.Dialector.Name() != "sqlite" {
		return nil
	}
	stmt := &gorm.Statement{DB: tx}
	if err := stmt.Parse(inst); err != nil {
		return err
	}
	key, err := lookup.KeyOf(inst)
	if err != nil {
		return err
	}
	var counts bool // by itself, and never backwards
	if err := tx.Raw("SELECT EXISTS (SELECT 1 FROM sqlite_sequence WHERE name = ?)", stmt.Schema.Table).Scan(&counts).Error; err != nil || counts {
		return err
	}
	var used, there uint
	kind := snippetContentType(reg.Proto.TableName())
	if err := errors.Join(
		tx.Raw("SELECT coalesce(max(object_id), 0) FROM gotail_revisions WHERE content_type = ?", kind).Scan(&used).Error,
		tx.Raw("SELECT coalesce(max("+tx.Statement.Quote(stmt.Schema.PrioritizedPrimaryField.DBName)+"), 0) FROM "+tx.Statement.Quote(stmt.Schema.Table)).Scan(&there).Error,
	); err != nil {
		return err
	}
	if used > there {
		key.Set(inst, used+1)
	}
	return nil
}

func (s *Server) apiSnippetUpdate(w http.ResponseWriter, r *http.Request) {
	reg, inst, ok := s.loadSnippet(w, r)
	if !ok {
		return
	}
	var vals map[string]string
	if !s.readJSON(w, r, &vals) {
		return
	}
	seen := s.snippetAsSeen(r, reg, inst)
	s.referToImages(r, inst, vals)
	err := bindForm(inst, vals, nil, false)
	if err == nil {
		err = s.saveSnippet(r, reg, inst, seen, "")
	}
	if err != nil {
		s.saveError(w, r, err)
		return
	}
	s.apiSnippetGet(w, r)
}

func (s *Server) apiSnippetDelete(w http.ResponseWriter, r *http.Request) {
	reg, inst, ok := s.loadSnippet(w, r)
	if !ok {
		return
	}
	if err := s.deleteSnippet(r.Context(), reg, inst); err != nil {
		s.saveError(w, r, err)
		return
	}
	s.answerDeleted(w, r, snippetContentType(reg.Proto.TableName()), reg.ID(inst))
}

func (s *Server) snippetInstance(ctx context.Context, reg *snippet.Registration, id uint) (any, error) {
	inst := reg.New()
	if err := lookup.First(s.DB.WithContext(ctx), inst, id); err != nil {
		return nil, err
	}
	return inst, nil
}
