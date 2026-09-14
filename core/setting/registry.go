// Package setting provides the singleton-settings abstraction: a model
// registers itself as a setting and gains exactly one editable row, managed
// under Settings in the admin. Unlike snippets, a setting type is not a
// collection — there is at most one entry per registered type, so projects
// can store their own configuration values (contact details, footer text,
// feature flags) as structured, admin-editable data.
package setting

import (
	"fmt"
	"math"
	"reflect"
	"sort"
	"sync"
)

// formField finds an exported, form-eligible field of t by Go name or JSON
// tag. Bookkeeping fields are skipped; settings carry no BasePage/SEOFields,
// so the store's bookkeeping set is sufficient here.
func formField(t reflect.Type, name string) (reflect.StructField, bool) {
	for i := 0; i < t.NumField(); i++ {
		f := t.Field(i)
		if !f.IsExported() || bookkeeping[f.Name] {
			continue
		}
		if f.Name == name {
			return f, true
		}
		if tag := f.Tag.Get("json"); tag != "" && tag != "-" && tag == name {
			return f, true
		}
	}
	return reflect.StructField{}, false
}

// defaultAssignable reports whether val can be written to a field of type t:
// the exact type (after dereferencing pointers), or an integer value that
// fits the field's integer width. A nil val is treated as absent.
func defaultAssignable(t reflect.Type, val any) bool {
	if val == nil {
		return true
	}
	dv := reflect.ValueOf(val)
	for t.Kind() == reflect.Pointer {
		t = t.Elem()
	}
	vt := dv.Type()
	if vt == t {
		return true
	}
	if !isIntKind(vt.Kind()) || !(isIntKind(t.Kind()) || isUintKind(t.Kind())) {
		return false
	}
	var n int64
	if isUintKind(vt.Kind()) {
		n = int64(dv.Uint()) // a uint64 above MaxInt64 wraps negative; only a uint64 target accepts it, handled below
	} else {
		n = dv.Int()
	}
	switch t.Kind() {
	case reflect.Int8:
		return n >= math.MinInt8 && n <= math.MaxInt8
	case reflect.Int16:
		return n >= math.MinInt16 && n <= math.MaxInt16
	case reflect.Int32:
		return n >= math.MinInt32 && n <= math.MaxInt32
	case reflect.Int64:
		return true
	case reflect.Uint8:
		return n >= 0 && n <= math.MaxUint8
	case reflect.Uint16:
		return n >= 0 && n <= math.MaxUint16
	case reflect.Uint32:
		return n >= 0 && n <= math.MaxUint32
	case reflect.Uint64:
		if isUintKind(vt.Kind()) {
			return true
		}
		return n >= 0
	}
	return false
}

func isIntKind(k reflect.Kind) bool {
	switch k {
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		return true
	}
	return false
}

func isUintKind(k reflect.Kind) bool {
	switch k {
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
		return true
	}
	return false
}

// checkDefaults validates Defaults() against the model's struct fields so a
// typo or wrong type fails fast at registration. Settings forms offer every
// field flat, so there is no hidden-field case to check.
func checkDefaults(table string, t reflect.Type, defaults map[string]any) {
	if len(defaults) == 0 {
		return
	}
	for name, val := range defaults {
		f, ok := formField(t, name)
		if !ok {
			panic(fmt.Sprintf("setting: table %q Defaults lists unknown field %q", table, name))
		}
		if val != nil && !defaultAssignable(f.Type, val) {
			panic(fmt.Sprintf("setting: table %q Defaults value for %q has type %s, field expects %s", table, name, reflect.TypeOf(val), f.Type))
		}
	}
}

// SettingMeta is the admin presentation metadata for a setting type: an
// optional icon — a path relative to the project's static directory (PNG or
// SVG), served at /static/<icon> and shown next to the type in the Settings
// directory; when it is empty the section's default glyph is shown, and
// DisableIcon disables the row icon entirely. Direct gives the type its own
// entry in the sidebar's Site group instead of listing it on the Settings
// page.
type SettingMeta struct {
	Icon        string
	DisableIcon bool
	Direct      bool
	Description string
}

// SettingInterface marks a model as a project setting: one row, editable in
// the admin under Settings. The interface carries only metadata; all
// persistence goes through the generic Store.
type SettingInterface interface {
	TableName() string
	DisplayName() string // Singular name for the admin, e.g. "Site settings"
	Meta() SettingMeta   // Admin presentation metadata (zero value is fine)
	// Defaults pre-fills the form with natural Go values, keyed by form field
	// name (the json tag), when the singleton row does not exist yet. nil
	// means no defaults; once saved, stored values always win.
	Defaults() map[string]any
}

// Registration is a registered setting type: its prototype, a factory for
// fresh instances, and its presentation metadata.
type Registration struct {
	Proto SettingInterface
	New   func() any // fresh instance via reflect.New
	Meta  SettingMeta
}

var (
	regMu    sync.RWMutex
	settings = map[string]*Registration{}
)

// RegisterSetting registers a setting model under its table name. All admin
// presentation metadata comes from the model itself (DisplayName() and
// Meta()); empty values are fine. The factory allocates fresh instances via
// reflection, so the caller's prototype is never mutated by form operations.
func RegisterSetting(model SettingInterface) *Registration {
	if model == nil {
		panic("setting: cannot register nil model")
	}
	table := model.TableName()
	if table == "" {
		panic("setting: model has empty TableName()")
	}

	t := reflect.TypeOf(model)
	if t.Kind() == reflect.Pointer {
		t = t.Elem()
	}
	checkDefaults(table, t, model.Defaults())
	reg := &Registration{
		Proto: model,
		New:   func() any { return reflect.New(t).Interface() },
		Meta:  model.Meta(),
	}

	regMu.Lock()
	defer regMu.Unlock()
	if _, exists := settings[table]; exists {
		panic(fmt.Sprintf("setting: table %q already registered", table))
	}
	settings[table] = reg
	return reg
}

// LookupSetting returns the registration for a table name.
func LookupSetting(table string) (*Registration, bool) {
	regMu.RLock()
	defer regMu.RUnlock()
	r, ok := settings[table]
	return r, ok
}

// AllSettings returns all registrations sorted by display name.
func AllSettings() []*Registration {
	regMu.RLock()
	defer regMu.RUnlock()
	out := make([]*Registration, 0, len(settings))
	for _, r := range settings {
		out = append(out, r)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Proto.DisplayName() < out[j].Proto.DisplayName() })
	return out
}

// ResetSettings clears the registry. Intended for tests.
func ResetSettings() {
	regMu.Lock()
	defer regMu.Unlock()
	settings = map[string]*Registration{}
}
