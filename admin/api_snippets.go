package admin

import (
	"fmt"
	"net/http"
	"reflect"
	"strconv"
	"strings"
	"time"

	"github.com/gotailhq/gotail/core/hooks"
	"github.com/gotailhq/gotail/core/snippet"
)

// snippetReg looks up the snippet registration for :table, answering 404.
func (s *Server) snippetReg(w http.ResponseWriter, r *http.Request) (*snippet.Registration, bool) {
	reg, ok := snippet.LookupSnippet(r.PathValue("table"))
	if !ok {
		apiError(w, http.StatusNotFound, "unknown snippet type")
		return nil, false
	}
	return reg, true
}

// apiSnippetTypes lists every registered snippet type. icon is null for the default
// glyph, "" for none, or a URL. direct types have a sidebar entry of their own.
func (s *Server) apiSnippetTypes(w http.ResponseWriter, r *http.Request) {
	types := make([]H, 0, len(snippet.AllSnippets()))
	for _, reg := range snippet.AllSnippets() {
		var icon interface{} = nil
		switch {
		case reg.Meta.DisableIcon:
			icon = ""
		case reg.Meta.Icon != "":
			icon = "/static/" + reg.Meta.Icon
		}
		types = append(types, H{
			"table":        reg.Proto.TableName(),
			"display_name": reg.DisplayName,
			"icon":         icon,
			"direct":       reg.Meta.Direct,
		})
	}
	writeJSON(w, http.StatusOK, H{"types": types})
}

// freshInstance allocates a new *T for the registration.
func freshInstance(reg *snippet.Registration) reflect.Value {
	return reflect.ValueOf(reg.New()) // *T
}

// snippetFormFields builds the edit form. When the model declares EditFields, the form
// follows those panels and hides every other field.
func snippetFormFields(reg *snippet.Registration, inst reflect.Value) []FieldView {
	specs := objectFields(inst)
	byName := map[string]fieldSpec{}
	for _, s := range specs {
		byName[s.Name] = s
		byName[s.GoName] = s
	}
	groups := reg.Proto.EditFields()
	if len(groups) == 0 {
		fields := make([]FieldView, 0, len(specs))
		for _, s := range specs {
			fields = append(fields, fieldViewFromSpec(s))
		}
		return fields
	}
	fields := make([]FieldView, 0)
	for _, g := range groups {
		for _, name := range g.Fields {
			s, ok := byName[name]
			if !ok {
				continue // validated at registration
			}
			fv := fieldViewFromSpec(s)
			fv.Group = g.Title
			fields = append(fields, fv)
		}
	}
	return fields
}

// apiSnippetList returns the table headers and one row per snippet. It takes q (searches
// the listed columns), page, per_page and id (a single item).
func (s *Server) apiSnippetList(w http.ResponseWriter, r *http.Request) {
	reg, ok := s.snippetReg(w, r)
	if !ok {
		return
	}
	ctx := r.Context()
	p := parseListPaging(r)

	t := reflect.TypeOf(reg.Proto)
	if t.Kind() == reflect.Pointer {
		t = t.Elem()
	}
	listFields := reg.Proto.ListFields()
	query := s.db.WithContext(ctx).Model(reg.Proto)
	if p.ID != 0 {
		query = query.Where("id = ?", p.ID)
	} else if p.Query != "" {
		like := "%" + strings.ToLower(likePattern(p.Query)) + "%"
		conds := make([]string, 0, len(listFields))
		args := make([]any, 0, len(listFields))
		for _, name := range listFields {
			conds = append(conds, "LOWER("+snippetColumn(name)+`) LIKE ? ESCAPE '\'`)
			args = append(args, like)
		}
		if len(conds) > 0 {
			query = query.Where(strings.Join(conds, " OR "), args...)
		}
	}
	var total int64
	if err := query.Count(&total).Error; err != nil {
		apiError(w, http.StatusInternalServerError, "listing snippets: "+err.Error())
		return
	}
	slicePtr := reflect.New(reflect.SliceOf(t)) // *[]T
	page := query.Order("id ASC")
	if p.PerPage > 0 {
		page = page.Limit(p.PerPage).Offset((p.Page - 1) * p.PerPage)
	}
	if err := page.Find(slicePtr.Interface()).Error; err != nil {
		apiError(w, http.StatusInternalServerError, "listing snippets: "+err.Error())
		return
	}
	slice := slicePtr.Elem()

	headers := append([]string{}, listFields...)
	type row struct {
		ID    uint     `json:"id"`
		Cells []string `json:"cells"`
	}
	rows := make([]row, 0, slice.Len())
	for i := 0; i < slice.Len(); i++ {
		e := slice.Index(i)
		id := e.FieldByName("ID").Uint()
		r := row{ID: uint(id)}
		for _, name := range listFields {
			f := e.FieldByName(name)
			if f.IsValid() {
				r.Cells = append(r.Cells, fieldDisplay(f))
			}
		}
		rows = append(rows, r)
	}

	writeJSON(w, http.StatusOK, H{
		"type_name": reg.DisplayName,
		"headers":   headers,
		"rows":      rows,
		"total":     int(total),
		"page":      p.Page,
		"per_page":  effectivePerPage(p, int(total)),
	})
}

// snippetColumn is a field's name in snake_case, used as its column name.
func snippetColumn(field string) string {
	var out []rune
	for i, r := range field {
		if r >= 'A' && r <= 'Z' {
			if i > 0 {
				out = append(out, '_')
			}
			r = r + ('a' - 'A')
		}
		out = append(out, r)
	}
	return string(out)
}

// apiSnippetNewForm returns the form for a new snippet, with the declared defaults.
func (s *Server) apiSnippetNewForm(w http.ResponseWriter, r *http.Request) {
	reg, ok := s.snippetReg(w, r)
	if !ok {
		return
	}
	inst := freshInstance(reg)
	applyDefaults(reg.Proto.Defaults(), inst)
	writeJSON(w, http.StatusOK, H{"type_name": reg.DisplayName, "fields": snippetFormFields(reg, inst)})
}

func (s *Server) apiSnippetGet(w http.ResponseWriter, r *http.Request) {
	reg, ok := s.snippetReg(w, r)
	if !ok {
		return
	}
	id, err := strconv.Atoi(r.PathValue("id"))
	if err != nil || id == 0 {
		apiError(w, http.StatusBadRequest, "invalid snippet id")
		return
	}
	inst := freshInstance(reg)
	if err := s.db.WithContext(r.Context()).First(inst.Interface(), id).Error; err != nil {
		apiError(w, http.StatusNotFound, "snippet not found")
		return
	}
	writeJSON(w, http.StatusOK, H{"id": id, "type_name": reg.DisplayName, "fields": snippetFormFields(reg, inst)})
}

// applyFormValues writes only the values that were sent. EditFields can hide a field from
// the form, and clearing one that nobody can see would lose its data.
func applyFormValues(inst reflect.Value, vals map[string]string) error {
	return bindFormValues(inst, vals, formBindOptions{present: true})
}

func (s *Server) apiSnippetNew(w http.ResponseWriter, r *http.Request) {
	reg, ok := s.snippetReg(w, r)
	if !ok {
		return
	}
	inst := freshInstance(reg)
	var vals map[string]string
	if err := decodeJSON(r, &vals); err != nil {
		apiError(w, http.StatusBadRequest, "invalid JSON body")
		return
	}
	if err := applyFormValues(inst, vals); err != nil {
		apiError(w, http.StatusBadRequest, err.Error())
		return
	}
	if err := hooks.Fire(r.Context(), hooks.HookBeforeSave, inst.Interface()); err != nil {
		apiError(w, http.StatusUnprocessableEntity, err.Error())
		return
	}
	if err := s.db.WithContext(r.Context()).Create(inst.Interface()).Error; err != nil {
		apiError(w, http.StatusInternalServerError, err.Error())
		return
	}
	idVal := inst.Elem().FieldByName("ID")
	var id uint
	if idVal.IsValid() {
		id = uint(idVal.Uint())
	}
	s.recordSnippetRevision(r.Context(), reg, inst, sessionUserIDValue(w, r), "Created")
	hooks.Fire(r.Context(), hooks.HookAfterSave, inst.Interface())
	s.searchSnippet(r.Context(), reg.Proto.TableName(), id)
	writeJSON(w, http.StatusCreated, H{"id": id})
}

func (s *Server) apiSnippetUpdate(w http.ResponseWriter, r *http.Request) {
	reg, ok := s.snippetReg(w, r)
	if !ok {
		return
	}
	id, err := strconv.Atoi(r.PathValue("id"))
	if err != nil || id == 0 {
		apiError(w, http.StatusBadRequest, "invalid snippet id")
		return
	}
	inst := freshInstance(reg)
	if err := s.db.WithContext(r.Context()).First(inst.Interface(), id).Error; err != nil {
		apiError(w, http.StatusNotFound, "snippet not found")
		return
	}
	var vals map[string]string
	if err := decodeJSON(r, &vals); err != nil {
		apiError(w, http.StatusBadRequest, "invalid JSON body")
		return
	}
	if err := applyFormValues(inst, vals); err != nil {
		apiError(w, http.StatusBadRequest, err.Error())
		return
	}
	if err := hooks.Fire(r.Context(), hooks.HookBeforeSave, inst.Interface()); err != nil {
		apiError(w, http.StatusUnprocessableEntity, err.Error())
		return
	}
	if err := s.db.WithContext(r.Context()).Save(inst.Interface()).Error; err != nil {
		apiError(w, http.StatusInternalServerError, err.Error())
		return
	}
	s.recordSnippetRevision(r.Context(), reg, inst, sessionUserIDValue(w, r), "")
	s.searchSnippet(r.Context(), reg.Proto.TableName(), uint(id))
	hooks.Fire(r.Context(), hooks.HookAfterSave, inst.Interface())
	writeJSON(w, http.StatusOK, H{"message": "Snippet saved"})
}

func (s *Server) apiSnippetDelete(w http.ResponseWriter, r *http.Request) {
	reg, ok := s.snippetReg(w, r)
	if !ok {
		return
	}
	id, err := strconv.Atoi(r.PathValue("id"))
	if err != nil || id == 0 {
		apiError(w, http.StatusBadRequest, "invalid snippet id")
		return
	}
	inst := freshInstance(reg)
	// Read first, so that the hook can be told what the deleted row held.
	_ = s.db.WithContext(r.Context()).First(inst.Interface(), id).Error
	if err := s.db.WithContext(r.Context()).Delete(inst.Interface(), id).Error; err != nil {
		apiError(w, http.StatusInternalServerError, "delete: "+err.Error())
		return
	}
	hooks.Fire(r.Context(), hooks.HookAfterDelete, inst.Interface())
	s.searchSnippetRemoved(r.Context(), reg.Proto.TableName(), uint(id))
	w.WriteHeader(http.StatusNoContent)
}

// fieldDisplay stringifies a struct field for table display.
func fieldDisplay(v reflect.Value) string {
	for v.Kind() == reflect.Pointer {
		if v.IsNil() {
			return ""
		}
		v = v.Elem()
	}
	switch v.Kind() {
	case reflect.String:
		return v.String()
	case reflect.Bool:
		if v.Bool() {
			return "yes"
		}
		return "no"
	case reflect.Struct:
		if t, ok := v.Interface().(time.Time); ok {
			// A time-only value is stored in year 1: show the time, not 0001-01-01.
			if t.Year() == 1 && t.Month() == 1 && t.Day() == 1 && !t.IsZero() {
				return t.Format("15:04")
			}
			return t.Format("2006-01-02")
		}
	}
	return fmt.Sprintf("%v", v.Interface())
}
