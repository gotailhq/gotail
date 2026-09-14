package admin

import (
	"fmt"
	"net/http"
	"reflect"
	"strconv"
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
		case reg.Config.DisableIcon:
			icon = ""
		case reg.Config.Icon != "":
			icon = "/static/" + reg.Config.Icon
		}
		types = append(types, gin.H{
			"table":        reg.Proto.TableName(),
			"display_name": reg.Config.DisplayName,
			"icon":         icon,
			"direct":       reg.Config.Direct,
		})
	}
	c.JSON(http.StatusOK, gin.H{"types": types})
}

// freshInstance allocates a new *T for the registration.
func freshInstance(reg *snippet.Registration) reflect.Value {
	return reflect.ValueOf(reg.New()) // *T
}

// apiSnippetList returns the table headers and one row per snippet.
func (s *Server) apiSnippetList(c *gin.Context) {
	reg, ok := s.snippetReg(c)
	if !ok {
		return
	}
	ctx := c.Request.Context()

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

	c.JSON(http.StatusOK, gin.H{
		"type_name": reg.Config.DisplayName,
		"headers":   headers,
		"rows":      rows,
	})
}

// apiSnippetNewForm returns the edit form fields for a fresh snippet.
func (s *Server) apiSnippetNewForm(c *gin.Context) {
	reg, ok := s.snippetReg(c)
	if !ok {
		return
	}
	fields := make([]FieldView, 0)
	for _, f := range objectFields(freshInstance(reg)) {
		fields = append(fields, fieldViewFromSpec(f))
	}
	c.JSON(http.StatusOK, gin.H{"type_name": reg.Config.DisplayName, "fields": fields})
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
	fields := make([]FieldView, 0)
	for _, f := range objectFields(inst) {
		fields = append(fields, fieldViewFromSpec(f))
	}
	c.JSON(http.StatusOK, gin.H{"id": id, "type_name": reg.Config.DisplayName, "fields": fields})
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
		fv := v.Field(i)
		kind, _, _, _ := describeField(f, fv)
		if err := setFieldValue(fv, kind, vals[name]); err != nil {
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
			return t.Format("2006-01-02")
		}
	}
	return fmt.Sprintf("%v", v.Interface())
}
