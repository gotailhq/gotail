package admin

import (
	"fmt"
	"net/http"
	"reflect"

	"gorm.io/gorm"

	"github.com/gotailhq/gotail/core/media"
	"github.com/gotailhq/gotail/core/rbac"
	"github.com/gotailhq/gotail/core/snippet"
	"github.com/gotailhq/gotail/internal/formfield"
)

// refersTo returns the model behind a field of references, and its columns for the key and the name.
func (s *Server) refersTo(f reflect.StructField) (model any, key, name string) {
	switch ref := reflect.Zero(baseType(f.Type)).Interface().(type) {
	case media.ImageRef:
		return media.NewImage(), "id", "title"
	case media.DocumentRef:
		return media.NewDocument(), "id", "title"
	case snippetRef:
		reg, ok := snippet.LookupSnippet(ref.SnippetTable())
		stmt := &gorm.Statement{DB: s.db}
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
	if controlOf(f) != kindSnippet && !s.can(r, rbac.PermMediaView) {
		return names, nil
	}
	var ids []uint
	for i := range rows.Len() {
		if id := parseID(cellText(f, rows.Index(i).FieldByIndex(f.Index))); id != 0 {
			ids = append(ids, id)
		}
	}
	var found []struct {
		ID   uint
		Name *string
	}
	db := s.db.WithContext(r.Context())
	columns := fmt.Sprintf("%s AS id, CAST(%s AS TEXT) AS name", db.Statement.Quote(key), db.Statement.Quote(name))
	err := db.Model(model).Select(columns).Where(map[string]any{key: ids}).Scan(&found).Error
	for _, row := range found {
		if row.Name != nil {
			names[row.ID] = *row.Name
		}
	}
	return names, err
}
