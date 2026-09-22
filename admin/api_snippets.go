package admin

import (
	"fmt"
	"net/http"
	"reflect"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/gotailhq/gotail/core/snippet"
)

// snippetReg looks up the snippet registration for :table, answering 404.
func (s *Server) snippetReg(c *gin.Context) (*snippet.Registration, bool) {
	reg, ok := snippet.LookupSnippet(c.Param("table"))
	if !ok {
		apiError(c, http.StatusNotFound, "unknown snippet type")
		return nil, false
	}
	return reg, true
}

// apiSnippetTypes lists every registered snippet type: the data the
// snippet_chooser block needs to offer its picker. The icon is three-state:
// null when no icon was registered (the UI shows the section's default
// glyph), "" when the icon was explicitly disabled, and a /static/<path> URL
// when a custom icon was registered. direct marks types that get their own
// sidebar entry instead of being listed under Snippets.
func (s *Server) apiSnippetTypes(c *gin.Context) {
	types := make([]gin.H, 0, len(snippet.AllSnippets()))
	for _, reg := range snippet.AllSnippets() {
		var icon interface{} = nil
		switch {
		case reg.Meta.DisableIcon:
			icon = ""
		case reg.Meta.Icon != "":
			icon = "/static/" + reg.Meta.Icon
		}
		types = append(types, gin.H{
			"table":        reg.Proto.TableName(),
			"display_name": reg.DisplayName,
			"icon":         icon,
			"direct":       reg.Meta.Direct,
		})
	}
	c.JSON(http.StatusOK, gin.H{"types": types})
}

// freshInstance allocates a new *T for the registration.
func freshInstance(reg *snippet.Registration) reflect.Value {
	return reflect.ValueOf(reg.New()) // *T
}

// snippetFormFields builds the edit form for one snippet instance. When the
// model declares EditFields, the form follows those panels: declaration order
// is display order and any field not listed is hidden; otherwise every field
// is offered flat in struct declaration order.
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
				continue // validated at registration; keep forward-compatible
			}
			fv := fieldViewFromSpec(s)
			fv.Group = g.Title
			fields = append(fields, fv)
		}
	}
	return fields
}

// apiSnippetList returns the table headers and one row per snippet. Optional
// ?q searches every displayed cell; ?page/?per_page paginate; ?id returns a
// single item. Rows are built reflectively, so search and paging happen in
// memory over the fetched set.
func (s *Server) apiSnippetList(c *gin.Context) {
	reg, ok := s.snippetReg(c)
	if !ok {
		return
	}
	ctx := c.Request.Context()
	p := parseListPaging(c)

	t := reflect.TypeOf(reg.Proto)
	if t.Kind() == reflect.Pointer {
		t = t.Elem()
	}
	slicePtr := reflect.New(reflect.SliceOf(t)) // *[]T
	if err := s.db.WithContext(ctx).Model(reg.Proto).Order("id ASC").Find(slicePtr.Interface()).Error; err != nil {
		apiError(c, http.StatusInternalServerError, "listing snippets: "+err.Error())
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
		for _, name := range reg.Proto.ListFields() {
			f := e.FieldByName(name)
			if f.IsValid() {
				r.Cells = append(r.Cells, fieldDisplay(f))
			}
		}
		rows = append(rows, r)
	}

	if p.ID != 0 {
		matched := rows[:0]
		for _, r := range rows {
			if r.ID == p.ID {
				matched = append(matched, r)
			}
		}
		rows = matched
	} else if p.Query != "" {
		q := strings.ToLower(p.Query)
		matched := rows[:0]
		for _, r := range rows {
			if strings.Contains(strings.ToLower(strings.Join(r.Cells, " ")), q) {
				matched = append(matched, r)
			}
		}
		rows = matched
	}

	total, start, end := slicePage(rows, p)
	c.JSON(http.StatusOK, gin.H{
		"type_name": reg.DisplayName,
		"headers":   headers,
		"rows":      rows[start:end],
		"total":     total,
		"page":      p.Page,
		"per_page":  effectivePerPage(p, total),
	})
}

// apiSnippetNewForm returns the edit form fields for a fresh snippet, with
// any declared defaults pre-filled.
func (s *Server) apiSnippetNewForm(c *gin.Context) {
	reg, ok := s.snippetReg(c)
	if !ok {
		return
	}
	inst := freshInstance(reg)
	applyDefaults(reg.Proto.Defaults(), inst)
	c.JSON(http.StatusOK, gin.H{"type_name": reg.DisplayName, "fields": snippetFormFields(reg, inst)})
}

// apiSnippetGet returns the edit form fields with the stored values.
func (s *Server) apiSnippetGet(c *gin.Context) {
	reg, ok := s.snippetReg(c)
	if !ok {
		return
	}
	id, err := strconv.Atoi(c.Param("id"))
	if err != nil || id == 0 {
		apiError(c, http.StatusBadRequest, "invalid snippet id")
		return
	}
	inst := freshInstance(reg)
	if err := s.db.WithContext(c.Request.Context()).First(inst.Interface(), id).Error; err != nil {
		apiError(c, http.StatusNotFound, "snippet not found")
		return
	}
	c.JSON(http.StatusOK, gin.H{"id": id, "type_name": reg.DisplayName, "fields": snippetFormFields(reg, inst)})
}

// applyFormValues copies JSON form values into a page or snippet instance.
// The binding is generic over struct fields, so the settings API reuses it.
func applyFormValues(inst reflect.Value, vals map[string]string) error {
	v := inst.Elem()
	for i := 0; i < v.NumField(); i++ {
		f := v.Type().Field(i)
		if !f.IsExported() || f.Anonymous || skipFieldNames[f.Name] {
			continue
		}
		name := f.Name
		if tag := f.Tag.Get("json"); tag != "" && tag != "-" {
			name = tag
		}
		form := vals[name]
		if isRequiredField(f) && form == "" {
			return fmt.Errorf("field %s is required", f.Name)
		}
		fv := v.Field(i)
		kind, _, _, _ := describeField(f, fv)
		var min, max *float64
		if kind == kindNumber || kind == kindFloat {
			min, max, _ = numberParams(f)
		}
		if err := setFieldValue(fv, kind, form, min, max); err != nil {
			return fmt.Errorf("field %s: %w", f.Name, err)
		}
	}
	return nil
}

// apiSnippetNew creates a snippet from raw form values.
func (s *Server) apiSnippetNew(c *gin.Context) {
	reg, ok := s.snippetReg(c)
	if !ok {
		return
	}
	inst := freshInstance(reg)
	var vals map[string]string
	if err := c.ShouldBindJSON(&vals); err != nil {
		apiError(c, http.StatusBadRequest, "invalid JSON body")
		return
	}
	if err := applyFormValues(inst, vals); err != nil {
		apiError(c, http.StatusBadRequest, err.Error())
		return
	}
	if err := s.db.WithContext(c.Request.Context()).Create(inst.Interface()).Error; err != nil {
		apiError(c, http.StatusInternalServerError, err.Error())
		return
	}
	idVal := inst.Elem().FieldByName("ID")
	var id uint
	if idVal.IsValid() {
		id = uint(idVal.Uint())
	}
	// The new snippet starts its history (see api_snippet_revisions.go).
	s.recordSnippetRevision(c.Request.Context(), reg, inst, sessionUserIDValue(c), "Created")
	c.JSON(http.StatusCreated, gin.H{"id": id})
}

// apiSnippetUpdate saves a snippet from raw form values.
func (s *Server) apiSnippetUpdate(c *gin.Context) {
	reg, ok := s.snippetReg(c)
	if !ok {
		return
	}
	id, err := strconv.Atoi(c.Param("id"))
	if err != nil || id == 0 {
		apiError(c, http.StatusBadRequest, "invalid snippet id")
		return
	}
	inst := freshInstance(reg)
	if err := s.db.WithContext(c.Request.Context()).First(inst.Interface(), id).Error; err != nil {
		apiError(c, http.StatusNotFound, "snippet not found")
		return
	}
	var vals map[string]string
	if err := c.ShouldBindJSON(&vals); err != nil {
		apiError(c, http.StatusBadRequest, "invalid JSON body")
		return
	}
	if err := applyFormValues(inst, vals); err != nil {
		apiError(c, http.StatusBadRequest, err.Error())
		return
	}
	if err := s.db.WithContext(c.Request.Context()).Save(inst.Interface()).Error; err != nil {
		apiError(c, http.StatusInternalServerError, err.Error())
		return
	}
	// Every save is a revision; identical content is skipped there, so pressing
	// Save twice does not pad the history.
	s.recordSnippetRevision(c.Request.Context(), reg, inst, sessionUserIDValue(c), "")
	c.JSON(http.StatusOK, gin.H{"message": "Snippet saved"})
}

// apiSnippetDelete removes a snippet.
func (s *Server) apiSnippetDelete(c *gin.Context) {
	reg, ok := s.snippetReg(c)
	if !ok {
		return
	}
	id, err := strconv.Atoi(c.Param("id"))
	if err != nil || id == 0 {
		apiError(c, http.StatusBadRequest, "invalid snippet id")
		return
	}
	inst := freshInstance(reg)
	if err := s.db.WithContext(c.Request.Context()).Delete(inst.Interface(), id).Error; err != nil {
		apiError(c, http.StatusInternalServerError, "delete: "+err.Error())
		return
	}
	c.Status(http.StatusNoContent)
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
			// A time-only value (stored against the year-1 sentinel date)
			// shows its time part instead of the meaningless 0001-01-01.
			if t.Year() == 1 && t.Month() == 1 && t.Day() == 1 && !t.IsZero() {
				return t.Format("15:04")
			}
			return t.Format("2006-01-02")
		}
	}
	return fmt.Sprintf("%v", v.Interface())
}
