package admin

import (
	"net/http"
	"reflect"
	"strings"
	"time"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"github.com/gotailhq/gotail/core/hooks"
	"github.com/gotailhq/gotail/core/snippet"
	"github.com/gotailhq/gotail/internal/formfield"
	"github.com/gotailhq/gotail/internal/lookup"
	"github.com/gotailhq/gotail/internal/rowlock"
)

func (s *Server) snippetReg(w http.ResponseWriter, r *http.Request) (*snippet.Registration, bool) {
	reg, ok := snippet.LookupSnippet(r.PathValue("table"))
	if !ok {
		apiError(w, http.StatusNotFound, "unknown snippet type")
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
		})
		counted[reg.Proto.TableName()] = s.db.Model(reg.Proto)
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

func freshInstance(reg *snippet.Registration) reflect.Value {
	return reflect.ValueOf(reg.New()) // *T
}

// snippetFormFields builds the edit form. When the model declares EditFields, the form
// follows those panels and hides every other field.
func snippetFormFields(reg *snippet.Registration, inst reflect.Value) []FieldView {
	groups := reg.EditFields()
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
	listFields := make([]reflect.StructField, len(reg.ListFields()))
	for i, name := range reg.ListFields() {
		listFields[i], _ = formfield.FindAny(t, name) // checked at registration
	}
	query := s.db.WithContext(ctx).Model(reg.Proto)
	if p.ID != 0 {
		query = query.Where(clause.Eq{Column: clause.PrimaryColumn, Value: p.ID})
	} else if p.Query != "" {
		query = query.Where(s.searchIn(reg, p.Query))
	}
	var total int64
	if err := query.Count(&total).Error; err != nil {
		s.fail(w, r, "listing snippets", err)
		return
	}
	slicePtr := reflect.New(reflect.SliceOf(t)) // *[]T
	page := query.Order(clause.OrderByColumn{Column: clause.PrimaryColumn})
	if p.PerPage > 0 {
		page = page.Limit(p.PerPage).Offset((p.Page - 1) * p.PerPage)
	}
	if err := page.Find(slicePtr.Interface()).Error; err != nil {
		s.fail(w, r, "listing snippets", err)
		return
	}
	slice := slicePtr.Elem()

	headers := make([]string, len(listFields))
	names := make([]map[uint]string, len(listFields))
	for i, f := range listFields {
		headers[i] = formfield.Label(f)
		var err error
		if names[i], err = s.namesIn(r, slice, f); err != nil {
			s.fail(w, r, "listing snippets", err)
			return
		}
	}
	type row struct {
		ID    uint     `json:"id"`
		Cells []string `json:"cells"`
	}
	rows := make([]row, 0, slice.Len())
	for i := 0; i < slice.Len(); i++ {
		e := slice.Index(i)
		r := row{ID: reg.ID(e.Interface())}
		for i, f := range listFields {
			text := cellText(f, e.FieldByIndex(f.Index))
			if name, found := names[i][parseID(text)]; found {
				text = name
			}
			r.Cells = append(r.Cells, text)
		}
		rows = append(rows, r)
	}

	writeJSON(w, http.StatusOK, H{
		"type_name":   reg.DisplayName,
		"description": reg.Meta.Description,
		"headers":     headers,
		"rows":        rows,
		"total":       int(total),
		"page":        p.Page,
		"per_page":    effectivePerPage(p, int(total)),
	})
}

// searchIn looks for text in SearchFields, or in ListFields when there are none.
func (s *Server) searchIn(reg *snippet.Registration, text string) *gorm.DB {
	found := s.db.Where("1 = 0")
	stmt := &gorm.Statement{DB: s.db}
	if err := stmt.Parse(reg.Proto); err != nil {
		return found
	}
	names := reg.SearchFields()
	if len(names) == 0 {
		names = reg.ListFields()
	}
	for _, name := range names {
		f, _ := formfield.FindAny(stmt.Schema.ModelType, name)
		col := stmt.Schema.LookUpField(f.Name)
		if col == nil || col.DBName == "" {
			continue
		}
		if model, key, name := s.refersTo(f); model != nil {
			found = found.Or("? IN (?)", clause.Column{Name: col.DBName}, s.db.Model(model).Select(key).Where(lookup.Contains(text, name)))
			continue
		}
		switch kind, mode := controlOf(f), dateMode(f); {
		case kind == kindTime && mode != "date":
			if from, to, ok := timeSpan(mode, text); ok {
				found = found.Or(clause.And(clause.Gte{Column: col.DBName, Value: from}, clause.Lt{Column: col.DBName, Value: to}))
			}
		case kind != kindCheckbox:
			found = found.Or(lookup.Contains(text, col.DBName))
		}
	}
	return found
}

// timeSpan is the month, day or minute that text names the way a list writes it.
func timeSpan(mode, text string) (from, to time.Time, ok bool) {
	var err error
	if mode == "time" {
		from, err = time.Parse("2006-01-02 15:04", "2000-01-01 "+text)
		return from, from.Add(time.Minute), err == nil
	}
	if from, err = time.ParseInLocation("2006-01", text, time.Local); err == nil {
		return from, from.AddDate(0, 1, 0), true
	}
	if from, err = time.ParseInLocation("2006-01-02", text, time.Local); err == nil {
		return from, from.AddDate(0, 0, 1), true
	}
	from, err = time.ParseInLocation("2006-01-02 15:04", text, time.Local)
	return from, from.Add(time.Minute), err == nil
}

// apiSnippetNewForm returns the form for a new snippet, with the declared defaults.
func (s *Server) apiSnippetNewForm(w http.ResponseWriter, r *http.Request) {
	reg, ok := s.snippetReg(w, r)
	if !ok {
		return
	}
	inst := freshInstance(reg)
	formfield.SetDefaults(inst.Elem(), reg.Defaults())
	writeJSON(w, http.StatusOK, H{"type_name": reg.DisplayName, "fields": snippetFormFields(reg, inst)})
}

func (s *Server) apiSnippetGet(w http.ResponseWriter, r *http.Request) {
	reg, inst, ok := s.loadSnippet(w, r)
	if !ok {
		return
	}
	id, fields := reg.ID(inst.Interface()), snippetFormFields(reg, inst)
	changed, err := s.lastChangeOf(r.Context(), snippetContentType(reg.Proto.TableName()), id, fields)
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
	inst := freshInstance(reg)
	var vals map[string]string
	if !readJSON(w, r, &vals) {
		return
	}
	formfield.SetDefaults(inst.Elem(), reg.Defaults())
	if err := bindForm(inst, vals, nil, false); err != nil {
		s.saveError(w, r, err)
		return
	}
	if err := s.saveSnippet(r, reg, inst); err != nil {
		s.saveError(w, r, err)
		return
	}
	auditObject(r, "snippet", reg.ID(inst.Interface()), snippetName(reg, inst))
	s.recordSnippetRevision(r.Context(), reg, reg.ID(inst.Interface()), "Created")
	writeJSON(w, http.StatusCreated, H{"id": reg.ID(inst.Interface())})
}

func (s *Server) loadSnippet(w http.ResponseWriter, r *http.Request) (*snippet.Registration, reflect.Value, bool) {
	reg, ok := s.snippetReg(w, r)
	if !ok {
		return nil, reflect.Value{}, false
	}
	id, ok := routeID(w, r, "snippet")
	if !ok {
		return nil, reflect.Value{}, false
	}
	inst, err := s.snippetInstance(r.Context(), reg, id)
	if err != nil {
		s.loadError(w, r, err, "snippet")
		return nil, reflect.Value{}, false
	}
	auditObject(r, "snippet", id, snippetName(reg, inst))
	return reg, inst, true
}

// snippetTitle is what the first column of the list shows.
func snippetTitle(reg *snippet.Registration, inst reflect.Value) string {
	names := reg.ListFields()
	if len(names) == 0 {
		return ""
	}
	f, _ := formfield.FindAny(inst.Elem().Type(), names[0])
	return cellText(f, inst.Elem().FieldByIndex(f.Index))
}

func snippetName(reg *snippet.Registration, inst reflect.Value) string {
	return strings.TrimSuffix(reg.DisplayName+": "+snippetTitle(reg, inst), ": ")
}

func (s *Server) saveSnippet(r *http.Request, reg *snippet.Registration, inst reflect.Value) error {
	ctx := r.Context()
	if err := hooks.Fire(ctx, hooks.HookBeforeSave, inst.Interface()); err != nil {
		return err
	}
	db, id := s.db.WithContext(ctx), reg.ID(inst.Interface())
	err := rowlock.ByID(db, freshInstance(reg).Interface(), id, func(tx *gorm.DB) error {
		if id > 0 {
			stored := freshInstance(reg)
			if err := lookup.First(tx, stored.Interface(), id); err != nil {
				return err
			}
			if err := unchanged(r, snippetFormFields(reg, stored)); err != nil {
				return err
			}
		}
		return saveForm(tx, inst.Interface())
	})
	if err != nil {
		return err
	}
	s.searchSnippet(ctx, reg.Proto.TableName(), reg.ID(inst.Interface()))
	hooks.Fire(ctx, hooks.HookAfterSave, inst.Interface())
	return nil
}

func (s *Server) apiSnippetUpdate(w http.ResponseWriter, r *http.Request) {
	reg, inst, ok := s.loadSnippet(w, r)
	if !ok {
		return
	}
	var vals map[string]string
	if !readJSON(w, r, &vals) {
		return
	}
	err := bindForm(inst, vals, nil, false)
	if err == nil {
		err = s.saveSnippet(r, reg, inst)
	}
	if err != nil {
		s.saveError(w, r, err)
		return
	}
	s.recordSnippetRevision(r.Context(), reg, reg.ID(inst.Interface()), "")
	s.apiSnippetGet(w, r)
}

func (s *Server) apiSnippetDelete(w http.ResponseWriter, r *http.Request) {
	reg, inst, ok := s.loadSnippet(w, r)
	if !ok {
		return
	}
	if err := s.db.WithContext(r.Context()).Delete(inst.Interface()).Error; err != nil {
		s.saveError(w, r, err)
		return
	}
	hooks.Fire(r.Context(), hooks.HookAfterDelete, inst.Interface())
	s.searchSnippetRemoved(r.Context(), reg.Proto.TableName(), reg.ID(inst.Interface()))
	w.WriteHeader(http.StatusNoContent)
}

func cellText(f reflect.StructField, v reflect.Value) string {
	v = reflect.Indirect(v)
	if !v.IsValid() {
		return ""
	}
	switch x := v.Interface().(type) {
	case bool:
		if x {
			return "Yes"
		}
		return "No"
	case time.Time:
		if x.IsZero() || dateMode(f) != "datetime" {
			return valueText(f, v)
		}
		return x.Local().Format("2006-01-02 15:04")
	}
	return valueText(f, v)
}
