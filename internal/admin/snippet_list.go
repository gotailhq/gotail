package admin

import (
	"encoding/json"
	"fmt"
	"net/http"
	"reflect"
	"slices"
	"strings"
	"time"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"gotail.org/core/media"
	"gotail.org/core/page"
	"gotail.org/core/rbac"
	"gotail.org/core/search"
	"gotail.org/core/snippet"
	"gotail.org/internal/formfield"
	"gotail.org/internal/lookup"
)

// apiSnippetList returns the table headers and one page of rows that match q, or those with some ids. q is looked for in the columns and in
// all texts of an entry, and those with q in their name come first. For the entries that somebody types by one of their fields, by names it:
// q is only looked for there, and that is the only column.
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
	stmt := &gorm.Statement{DB: s.DB}
	if err := stmt.Parse(reg.Proto); err != nil {
		s.fail(w, r, "listing snippets", err)
		return
	}
	listed := reg.ListFields()
	by, isTyped := formfield.Find(t, r.URL.Query().Get("by"))
	if isTyped = isTyped && formfield.Base(by.Type).Kind() == reflect.String; isTyped {
		listed = []string{by.Name}
	}
	searched := slices.DeleteFunc(slices.Clone(listed), func(name string) bool {
		f, _ := formfield.FindAny(t, name)
		return !isTyped && !formfield.IsInSearch(f)
	})
	order := clause.OrderBy{Columns: []clause.OrderByColumn{{Column: clause.PrimaryColumn}}}
	if p.Query != "" && !isTyped && reg.HasName() {
		order = clause.OrderBy{Expression: nameFirst(p.Query, "title", false, func(is clause.Expression) clause.Expression { return isCalled(reg, is) })}
	} else if isTyped || p.Query != "" && len(listed) > 0 {
		name, _ := formfield.FindAny(t, listed[0])
		if col := stmt.Schema.LookUpField(name.Name); col != nil && col.DBName != "" && formfield.Base(name.Type).Kind() == reflect.String {
			order = clause.OrderBy{Expression: nameFirst(p.Query, col.DBName, isTyped, func(is clause.Expression) clause.Expression { return is })}
		}
	}
	listFields := make([]reflect.StructField, len(listed))
	for i, name := range listed {
		listFields[i], _ = formfield.FindAny(t, name) // checked at registration
	}
	query := s.DB.WithContext(ctx).Model(reg.Proto)
	filters, err := s.narrowed(r, reg, stmt.Schema, &query)
	if err != nil {
		apiError(w, http.StatusBadRequest, err.Error())
		return
	}
	switch {
	case len(p.IDs) > 0:
		query = query.Where(clause.Eq{Column: clause.PrimaryColumn, Value: p.IDs})
	case p.Query != "":
		found := s.searchIn(reg, searched, p.Query)
		if !isTyped {
			found = found.Or(s.DB.WithContext(ctx).Scopes(search.For(p.Query)))
		}
		query = query.Where(found)
	}
	slicePtr := reflect.New(reflect.SliceOf(t)) // *[]T
	total, err := lookup.Page(query.Clauses(order), p.PerPage, (p.Page-1)*p.PerPage, slicePtr.Interface())
	if err != nil {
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
		Name  string   `json:"name,omitempty"` // when it is not in the first cell
		Cells []string `json:"cells"`
	}
	rows := make([]row, 0, slice.Len())
	for i := 0; i < slice.Len(); i++ {
		e := slice.Index(i)
		r := row{ID: reg.ID(e.Interface()), Cells: []string{}}
		if name := reg.Name(e.Addr().Interface()); name != "" && len(listed) == 0 {
			r.Cells = append(r.Cells, name)
		} else if !isTyped {
			r.Name = name
		}
		for i, f := range listFields {
			text := cellText(f, e.FieldByIndex(f.Index))
			if names[i] != nil {
				parts := strings.Split(text, ", ")
				for at, id := range parts {
					if name, found := names[i][parseID(id)]; found {
						parts[at] = name
					} else { // it is in the trash bin, or not for this reader
						parts[at] = "#" + id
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
		"filters":     filters,
		"rows":        rows,
		"total":       int(total),
		"page":        p.Page,
		"per_page":    effectivePerPage(p, int(total)),
	})
}

// isCalled is true for the entries of a type whose names are like this. The index has what their String method says as the title.
func isCalled(reg *snippet.Registration, isLike clause.Expression) clause.Expression {
	return clause.Expr{SQL: "? IN (SELECT object_id FROM gotail_content_index WHERE content_type = ? AND ?)",
		Vars: []any{clause.PrimaryColumn, search.SnippetKey(reg.Proto.TableName()), isLike}}
}

// hasWords is true where a column has all words of a text, or nil without any.
func hasWords(text, column string) clause.Expression {
	var all []clause.Expression
	for _, word := range lookup.Words(text) {
		all = append(all, lookup.Contains(word, column))
	}
	if len(all) == 0 {
		return nil
	}
	return clause.And(all...)
}

// nameFirst orders entries by where text is in their name: that is all of it, it begins with it, it has all of the words, or it is elsewhere.
// where turns a condition for the column into one for an entry.
func nameFirst(text, column string, isSorted bool, where func(clause.Expression) clause.Expression) clause.Expression {
	order := clause.Expr{SQL: "CASE WHEN ? THEN 0 WHEN ? THEN 1", Vars: []any{where(lookup.Is(text, column)), where(lookup.Begins(text, column))}}
	if all := hasWords(text, column); all != nil {
		order.SQL, order.Vars = order.SQL+" WHEN ? THEN 2", append(order.Vars, where(all))
	}
	order.SQL += " ELSE 3 END, "
	if isSorted {
		order.SQL, order.Vars = order.SQL+"?, ", append(order.Vars, clause.Column{Name: column})
	}
	order.SQL, order.Vars = order.SQL+"?", append(order.Vars, clause.PrimaryColumn)
	return order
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
			matching := s.DB.Model(model).Select("? AS id", clause.Column{Name: key})
			if other, ok := namedByItself(f); !ok {
				matching = matching.Where(lookup.Contains(text, name))
			} else if all := hasWords(text, "title"); all != nil {
				matching = matching.Where(isCalled(other, all))
			} else {
				continue
			}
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
				found = found.Or(s.between(f, clause.Column{Name: col.DBName}, from, to))
			}
		case kind != kindCheckbox:
			found = found.Or(lookup.Contains(text, col.DBName))
			for _, c := range formfield.ChoicesOf(formfield.One(f.Type)) { // the list shows their labels
				if strings.Contains(strings.ToLower(c.Label), strings.ToLower(text)) {
					found = found.Or(s.hasValue(f, col.DBName, c.Value))
				}
			}
		}
	}
	return found
}

// hasValue finds a value in the column of a field with a list of them, or with this one alone.
func (s *Server) hasValue(f reflect.StructField, column, value string) *gorm.DB {
	at := clause.Column{Name: column}
	between := s.DB.Where(listed+" LIKE ?", at, "%,"+value+",%")
	if formfield.One(f.Type).Kind() != reflect.String {
		return between
	}
	found := s.DB.Where("CAST(? AS TEXT) = ?", at, value)
	if formfield.IsList(f.Type) && !formfield.NeedsColumn(f.Type) { // the project stores it itself, such as News,Sport
		found = between
	}
	escaped, _ := json.Marshal(value) // "Sea \u0026 sun"
	plain := strings.Trim(formfield.ListText(reflect.ValueOf([]string{value})), "[]")
	return found.Or(lookup.Contains(string(escaped), column)).Or(lookup.Contains(plain, column))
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

// namedByItself returns the type behind a field with references to snippets that have a String method.
func namedByItself(f reflect.StructField) (*snippet.Registration, bool) {
	ref, ok := reflect.Zero(formfield.One(f.Type)).Interface().(snippetRef)
	if !ok {
		return nil, false
	}
	reg, ok := snippet.LookupSnippet(ref.SnippetTable())
	return reg, ok && reg.HasName()
}

// refersTo returns the model behind a field with a reference or a list of them, and its columns for the key and the name, which is empty for
// snippets that have a String method.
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
		if !ok || stmt.Parse(reg.Proto) != nil {
			break
		}
		if reg.HasName() {
			return reg.Proto, stmt.Schema.PrioritizedPrimaryField.DBName, ""
		}
		if len(reg.ListFields()) == 0 {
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
	db := s.DB.WithContext(r.Context())
	if reg, ok := namedByItself(f); ok {
		found := reflect.New(reflect.SliceOf(reflect.TypeOf(reg.New()).Elem()))
		err := db.Where(map[string]any{key: ids}).Find(found.Interface()).Error
		for i := range found.Elem().Len() {
			row := found.Elem().Index(i).Addr().Interface()
			names[reg.ID(row)] = snippetTitle(reg, row)
		}
		return names, err
	}
	var found []struct {
		ID   uint
		Name *string
	}
	columns := fmt.Sprintf("%s AS id, CAST(%s AS TEXT) AS name", db.Statement.Quote(key), db.Statement.Quote(name))
	err := db.Model(model).Select(columns).Where(map[string]any{key: ids}).Scan(&found).Error
	for _, row := range found {
		if row.Name != nil {
			names[row.ID] = *row.Name
		}
	}
	return names, err
}
