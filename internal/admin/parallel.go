package admin

import (
	"cmp"
	"context"
	"crypto/sha256"
	"database/sql/driver"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"reflect"
	"slices"
	"strconv"

	"gorm.io/gorm"

	"gotail.org/core/hooks"
	"gotail.org/core/media"
	"gotail.org/core/page"
	"gotail.org/core/versioning"
	"gotail.org/internal/lookup"
	"gotail.org/internal/registered"
	"gotail.org/internal/rowlock"
)

// Several people may have the same page or snippet open. The answers with its content name
// a version, and a request about another one, as in ?version=, is refused. Also without that, a
// request changes only what it has read itself, or it would take back what somebody saves meanwhile.
// What code changes meanwhile in a field that is not in the form stays as well.

var errOutdated = errors.New("admin: the content has changed since it was read")

func versionOf(fields []FieldView) string {
	content, _ := json.Marshal(contentSnapshot(fields))
	sum := sha256.Sum256(content)
	return hex.EncodeToString(sum[:8])
}

// asRead is for a change of item, and comes before item gets other values. Call what it returns with the stored item, right before that is
// replaced.
func asRead[T any](db *gorm.DB, r *http.Request, item T, form func(T) []FieldView) func(stored T) error {
	version := versionOf(form(item))
	read, err := columnValues(db, item)
	return func(stored T) error {
		if err != nil {
			return err
		}
		if now := versionOf(form(stored)); now != version || now != cmp.Or(r.URL.Query().Get("version"), version) {
			return errOutdated
		}
		return keepOthers(db, item, stored, read)
	}
}

// asSeen is asRead for a page.
func (s *Server) asSeen(r *http.Request, p page.PageInterface) page.Condition {
	return asRead(s.DB, r, p, pageFormFields)
}

// The forms of settings, images, documents and accounts send only what was edited. So they need no version: a request puts what it has
// changed into the row as it is by then.

// saveRow stores what change does with item, which the request has read. A setting may have no row yet.
func (s *Server) saveRow(ctx context.Context, item any, what string, isSetting bool, change func() error) error {
	read, err := columnValues(s.DB, item)
	if err == nil {
		err = change()
	}
	if err == nil {
		err = hooks.Fire(ctx, hooks.HookBeforeSave, item)
	}
	if err != nil {
		return err
	}
	key, err := lookup.KeyOf(item)
	if err != nil {
		return err
	}
	db := registered.Asked(s.DB.WithContext(ctx))
	stored := reflect.New(reflect.TypeOf(item).Elem()).Interface()
	save := func(tx *gorm.DB) error {
		err := lookup.First(tx, stored, key.Get(item))
		if err == nil {
			err = keepOthers(tx, item, stored, read)
		} else if isSetting && errors.Is(err, gorm.ErrRecordNotFound) {
			err = nil
		}
		if err != nil {
			return err
		}
		return saveForm(tx, item, what, false)
	}
	if isSetting {
		return rowlock.Table(db, stored, save)
	}
	return rowlock.ByID(db, stored, key.Get(item), save)
}

// columnValues has something else for a column of item whenever that is changed.
func columnValues(db *gorm.DB, item any) (map[string]any, error) {
	stmt, values := &gorm.Statement{DB: db}, map[string]any{}
	if err := stmt.Parse(item); err != nil {
		return nil, err
	}
	for name, f := range stmt.Schema.FieldsByDBName {
		value, _ := f.ValueOf(db.Statement.Context, reflect.ValueOf(item).Elem())
		if stored, err := driver.DefaultParameterConverter.ConvertValue(value); err == nil {
			values[name] = stored
		} else { // a type that refuses to be empty, as it still is here
			values[name] = reflect.Indirect(reflect.ValueOf(value)).Interface()
		}
	}
	if m, isImage := item.(media.ImageModel); isImage { // these two are one field of the form
		values["focal_point_x"], values["focal_point_y"] = focalPoint(m.Base()), focalPoint(m.Base())
	}
	return values, nil
}

// keepOthers gives item what is stored now, except where the request has changed what it had read.
func keepOthers(db *gorm.DB, item, stored any, read map[string]any) error {
	changed, err := columnValues(db, item)
	if err != nil {
		return err
	}
	stmt := &gorm.Statement{DB: db}
	if err := stmt.Parse(item); err != nil {
		return err
	}
	for name, f := range stmt.Schema.FieldsByDBName {
		if reflect.DeepEqual(changed[name], read[name]) {
			now := f.ReflectValueOf(db.Statement.Context, reflect.ValueOf(stored).Elem())
			f.ReflectValueOf(db.Statement.Context, reflect.ValueOf(item).Elem()).Set(now)
		}
	}
	return nil
}

type lastChange struct {
	By  string `json:"by"`
	At  string `json:"at"`
	Own bool   `json:"own"` // by the signed-in account
}

// lastChangeOf tells who made the content what it is, or nil when that was no account.
func (s *Server) lastChangeOf(ctx context.Context, contentType string, id uint, model any, fields []FieldView) (*lastChange, error) {
	var found []versioning.Revision
	err := s.DB.WithContext(ctx).
		Where("content_type = ? AND object_id = ? AND comment NOT IN ?", contentType, id, []string{"Published", "Unpublished"}).
		Order("created_at DESC, id DESC").Limit(1).Find(&found).Error
	if err != nil || len(found) == 0 {
		return nil, err
	}
	last := found[0]
	if !holds(&last, model, contentSnapshot(fields)) {
		return nil, nil
	}
	names, err := s.revisionAuthors(ctx, found)
	return &lastChange{names[last.CreatedBy], fmtTime(&last.CreatedAt), last.CreatedBy == accountID(ctx)}, err
}

// apiChangedSince compares the form values in the body with what is stored now.
func (s *Server) apiChangedSince(of historyOf) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if st := auditStateOf(r); st != nil {
			st.recorded = true // nothing to record: it only reads
		}
		h, ok := of(w, r)
		if !ok {
			return
		}
		var vals map[string]string
		if !s.readJSON(w, r, &vals) {
			return
		}
		old := slices.Clone(h.fields)
		for i, f := range old {
			old[i].Value = vals[f.Name]
			if f.Kind == "checkbox" {
				old[i].Value = strconv.FormatBool(ticked(vals[f.Name]))
			}
		}
		writeJSON(w, http.StatusOK, H{"changes": s.changes(r, h.fields, contentSnapshot(old), contentSnapshot(h.fields))})
	}
}
