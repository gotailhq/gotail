package admin

import (
	"fmt"
	"net/http"
	"reflect"
	"strconv"
	"strings"
	"time"

	"gorm.io/gorm"

	"github.com/gotailhq/gotail/core/hooks"
	"github.com/gotailhq/gotail/core/snippet"
	"github.com/gotailhq/gotail/internal/formfield"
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
	groups := reg.Proto.EditFields()
	if len(groups) == 0 {
		return modelExtraFields(inst.Interface(), nil)
	}
	byName := map[string]FieldView{}
	for _, f := range modelFields(inst) {
		byName[f.Name] = f.FieldView
		byName[f.GoName] = f.FieldView
	}
	fields := make([]FieldView, 0)
	for _, g := range groups {
		for _, name := range g.Fields {
			fv := byName[name] // checked at registration
			fv.Group = g.Title
			fields = append(fields, fv)
		}
	}
	return fields
}

// apiSnippetList returns the table headers and one page of rows that match q, or one id.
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
	listFields := make([]reflect.StructField, len(reg.Proto.ListFields()))
	for i, name := range reg.Proto.ListFields() {
		listFields[i], _ = formfield.FindAny(t, name) // checked at registration
	}
	query := s.db.WithContext(ctx).Model(reg.Proto)
	if p.ID != 0 {
		query = query.Where("id = ?", p.ID)
	} else if p.Query != "" {
		like := strings.ToLower(likePattern(p.Query))
		var conds []string
		var args []any
		for _, col := range s.searchColumns(reg) {
			conds = append(conds, "LOWER(CAST("+col+` AS TEXT)) LIKE ? ESCAPE '\'`)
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

	headers := append([]string{}, reg.Proto.ListFields()...)
	type row struct {
		ID    uint     `json:"id"`
		Cells []string `json:"cells"`
	}
	rows := make([]row, 0, slice.Len())
	for i := 0; i < slice.Len(); i++ {
		e := slice.Index(i)
		id := e.FieldByName("ID").Uint()
		r := row{ID: uint(id)}
		for _, f := range listFields {
			r.Cells = append(r.Cells, cellText(f, e.FieldByIndex(f.Index)))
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

// searchColumns returns the columns of SearchFields, or of ListFields when there are none.
func (s *Server) searchColumns(reg *snippet.Registration) []string {
	stmt := &gorm.Statement{DB: s.db}
	if err := stmt.Parse(reg.Proto); err != nil {
		return nil
	}
	names := reg.Proto.SearchFields()
	if len(names) == 0 {
		names = reg.Proto.ListFields()
	}
	var out []string
	for _, name := range names {
		f, _ := formfield.FindAny(stmt.Schema.ModelType, name)
		if col := stmt.Schema.LookUpField(f.Name); col != nil && col.DBName != "" {
			out = append(out, stmt.Quote(col.DBName))
		}
	}
	return out
}

// apiSnippetNewForm returns the form for a new snippet, with the declared defaults.
func (s *Server) apiSnippetNewForm(w http.ResponseWriter, r *http.Request) {
	reg, ok := s.snippetReg(w, r)
	if !ok {
		return
	}
	inst := freshInstance(reg)
	formfield.SetDefaults(inst.Elem(), reg.Proto.Defaults())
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

func (s *Server) apiSnippetNew(w http.ResponseWriter, r *http.Request) {
	reg, ok := s.snippetReg(w, r)
	if !ok {
		return
	}
	inst := freshInstance(reg)
	var vals map[string]string
	if !readJSON(w, r, &vals) {
		return
	}
	formfield.SetDefaults(inst.Elem(), reg.Proto.Defaults())
	if err := bindForm(inst, vals, nil, false); err != nil {
		formError(w, err)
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
	if !readJSON(w, r, &vals) {
		return
	}
	if err := bindForm(inst, vals, nil, false); err != nil {
		formError(w, err)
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

// cellText is a field's value in a list.
func cellText(f reflect.StructField, v reflect.Value) string {
	v = reflect.Indirect(v)
	if !v.IsValid() {
		return ""
	}
	switch x := v.Interface().(type) {
	case bool:
		if x {
			return "yes"
		}
		return "no"
	case time.Time:
		if x.IsZero() || dateMode(f) != "datetime" {
			return valueText(f, v)
		}
		return x.UTC().Format("2006-01-02 15:04")
	}
	return fmt.Sprint(v.Interface())
}
