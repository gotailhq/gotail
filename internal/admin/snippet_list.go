package admin

import (
	"encoding/json"
	"fmt"
	"net/http"
	"reflect"
	"strings"
	"time"
	"unicode/utf8"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"gotail.org/core/media"
	"gotail.org/core/page"
	"gotail.org/core/rbac"
	"gotail.org/core/snippet"
	"gotail.org/internal/formfield"
	"gotail.org/internal/lookup"
)

// apiSnippetList returns the table headers and one page of rows that match q, or one id, or several ids. For the entries that somebody types
// by one of their fields, by names it: q is looked for there, that is the only column, and the one that is q comes first, before those that
// begin with it.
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
	listed, searched := reg.ListFields(), reg.SearchFields()
	if len(searched) == 0 {
		searched = listed
	}
	order := clause.OrderBy{Columns: []clause.OrderByColumn{{Column: clause.PrimaryColumn}}}
	if by, ok := formfield.Find(t, r.URL.Query().Get("by")); ok && formfield.Base(by.Type).Kind() == reflect.String {
		listed, searched = []string{by.Name}, []string{by.Name}
		stmt := &gorm.Statement{DB: s.DB}
		if err := stmt.Parse(reg.Proto); err != nil {
			s.fail(w, r, "listing snippets", err)
			return
		}
		column := stmt.Schema.LookUpField(by.Name).DBName
		begins, named := lookup.Begins(p.Query, column), clause.Column{Name: column}
		order = clause.OrderBy{Expression: clause.Expr{SQL: "CASE WHEN ? AND LENGTH(?) = ? THEN 0 WHEN ? THEN 1 ELSE 2 END, ?, ?",
			Vars: []any{begins, named, utf8.RuneCountInString(p.Query), begins, named, clause.PrimaryColumn}}}
	}
	listFields := make([]reflect.StructField, len(listed))
	for i, name := range listed {
		listFields[i], _ = formfield.FindAny(t, name) // checked at registration
	}
	query := s.DB.WithContext(ctx).Model(reg.Proto)
	switch {
	case p.ID != 0:
		query = query.Where(clause.Eq{Column: clause.PrimaryColumn, Value: p.ID})
	case len(p.IDs) > 0:
		query = query.Where(clause.Eq{Column: clause.PrimaryColumn, Value: p.IDs})
	case p.Query != "":
		query = query.Where(s.searchIn(reg, searched, p.Query))
	}
	var total int64
	if err := query.Count(&total).Error; err != nil {
		s.fail(w, r, "listing snippets", err)
		return
	}
	slicePtr := reflect.New(reflect.SliceOf(t)) // *[]T
	page := query.Clauses(order)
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
		r := row{ID: reg.ID(e.Interface()), Cells: []string{}}
		for i, f := range listFields {
			text := cellText(f, e.FieldByIndex(f.Index))
			if names[i] != nil {
				parts := strings.Split(text, ", ")
				for at, id := range parts {
					if name, found := names[i][parseID(id)]; found {
						parts[at] = name
					}
				}
				text = strings.Join(parts, ", ")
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

func cellText(f reflect.StructField, v reflect.Value) string {
	v = reflect.Indirect(v)
	if !v.IsValid() {
		return ""
	}
	switch x := v.Interface().(type) {
	case time.Time:
		if x.IsZero() || formfield.DateMode(f.Tag) != "datetime" {
			return valueText(f, v)
		}
		return x.Local().Format("2006-01-02 15:04")
	case fmt.Stringer:
		return fmt.Sprint(x) // which gets along with a number that has no name
	}
	if formfield.IsList(v.Type()) {
		labels := make([]string, v.Len())
		for i := range labels {
			labels[i] = fmt.Sprint(v.Index(i).Interface())
		}
		return strings.Join(labels, ", ")
	}
	if v.Kind() == reflect.Bool {
		if v.Bool() {
			return "Yes"
		}
		return "No"
	}
	return valueText(f, v)
}

// listed is ,7,12, for a column with a list, [7,12] or ["7", "12"], and ,7, for one with a single value.
const listed = `',' || REPLACE(REPLACE(REPLACE(REPLACE(CAST(? AS TEXT), '"', ''), '[', ''), ']', ''), ', ', ',') || ','`

// inList finds an ID in a column with a list of them.
const inList = `EXISTS (SELECT 1 FROM (?) AS found WHERE ` + listed + ` LIKE '%,' || CAST(found.id AS TEXT) || ',%')`

// searchIn looks for text in the fields with these names.
func (s *Server) searchIn(reg *snippet.Registration, names []string, text string) *gorm.DB {
	found := s.DB.Where("1 = 0")
	stmt := &gorm.Statement{DB: s.DB}
	if err := stmt.Parse(reg.Proto); err != nil {
		return found
	}
	for _, name := range names {
		f, _ := formfield.FindAny(stmt.Schema.ModelType, name)
		col := stmt.Schema.LookUpField(f.Name)
		if col == nil || col.DBName == "" {
			continue
		}
		if model, key, name := s.refersTo(f); model != nil {
			matching := s.DB.Model(model).Select("? AS id", clause.Column{Name: key}).Where(lookup.Contains(text, name))
			if formfield.IsList(f.Type) {
				found = found.Or(inList, matching, clause.Column{Table: stmt.Schema.Table, Name: col.DBName})
			} else {
				found = found.Or("? IN (?)", clause.Column{Name: col.DBName}, matching)
			}
			continue
		}
		switch kind, mode := controlOf(f), formfield.DateMode(f.Tag); {
		case kind == kindTime && mode != "date":
			if from, to, ok := timeSpan(mode, text); ok {
				found = found.Or(clause.And(clause.Gte{Column: col.DBName, Value: from}, clause.Lt{Column: col.DBName, Value: to}))
			}
		case kind != kindCheckbox:
			found = found.Or(lookup.Contains(text, col.DBName))
			for _, c := range formfield.ChoicesOf(formfield.One(f.Type)) { // the list shows their labels
				if strings.Contains(strings.ToLower(c.Label), strings.ToLower(text)) {
					inJSON, _ := json.Marshal(c.Value) // "Sea \u0026 sun"
					found = found.Or(listed+" LIKE ?", clause.Column{Name: col.DBName}, "%,"+c.Value+",%").Or(lookup.Contains(string(inJSON), col.DBName))
				}
			}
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

// refersTo returns the model behind a field with a reference or a list of them, and its columns for the key and the name.
func (s *Server) refersTo(f reflect.StructField) (model any, key, name string) {
	switch ref := reflect.Zero(formfield.One(f.Type)).Interface().(type) {
	case media.ImageRef:
		return media.NewImage(), "id", "title"
	case media.DocumentRef:
		return media.NewDocument(), "id", "title"
	case pageRef:
		return &page.BasePage{}, "id", "title"
	case snippetRef:
		reg, ok := snippet.LookupSnippet(ref.SnippetTable())
		stmt := &gorm.Statement{DB: s.DB}
		if !ok || len(reg.ListFields()) == 0 || stmt.Parse(reg.Proto) != nil {
			break
		}
		first, _ := formfield.FindAny(stmt.Schema.ModelType, reg.ListFields()[0])
		if col := stmt.Schema.LookUpField(first.Name); col != nil && col.DBName != "" {
			return reg.Proto, stmt.Schema.PrioritizedPrimaryField.DBName, col.DBName
		}
	}
	return nil, "", ""
}

func (s *Server) namesIn(r *http.Request, rows reflect.Value, f reflect.StructField) (map[uint]string, error) {
	model, key, name := s.refersTo(f)
	if model == nil {
		return nil, nil
	}
	names := map[uint]string{0: ""}
	mayView := map[string]rbac.Perm{kindImage: rbac.PermMediaView, kindDocument: rbac.PermMediaView, kindPage: rbac.PermPageView}
	if perm := mayView[kindOfRef(formfield.One(f.Type))]; perm != "" && !s.can(r, perm) {
		return names, nil
	}
	var ids []uint
	for i := range rows.Len() {
		for text := range strings.SplitSeq(cellText(f, rows.Index(i).FieldByIndex(f.Index)), ", ") {
			if id := parseID(text); id != 0 {
				ids = append(ids, id)
			}
		}
	}
	var found []struct {
		ID   uint
		Name *string
	}
	db := s.DB.WithContext(r.Context())
	columns := fmt.Sprintf("%s AS id, CAST(%s AS TEXT) AS name", db.Statement.Quote(key), db.Statement.Quote(name))
	err := db.Model(model).Select(columns).Where(map[string]any{key: ids}).Scan(&found).Error
	for _, row := range found {
		if row.Name != nil {
			names[row.ID] = *row.Name
		}
	}
	return names, err
}
