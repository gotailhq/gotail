// Package setting registers settings: models with at most one row, edited in the admin.
package setting

import (
	"fmt"
	"math"
	"reflect"
	"sort"
	"sync"
)

// formField finds a form field of t by Go name or json tag.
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

// defaultAssignable accepts t's own type, or a signed integer that fits a sized integer.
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
		n = int64(dv.Uint())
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

// checkDefaults panics on a wrong Defaults entry, so a mistake fails at registration.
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

// SettingMeta is how the admin presents a setting type. Icon is a PNG or SVG path under
// the static directory; Direct gives the type its own sidebar entry under Site.
type SettingMeta struct {
	Icon        string
	DisableIcon bool
	Direct      bool
	Description string
}

// SettingInterface is implemented by every setting model. It holds only metadata.
type SettingInterface interface {
	TableName() string
	DisplayName() string // Singular name for the admin, e.g. "Site settings"
	Meta() SettingMeta   // Admin presentation metadata (zero value is fine)
	// Defaults fills the form until the first save, keyed by Go field name or json tag.
	Defaults() map[string]any
}

// Registration is a registered setting type.
type Registration struct {
	Proto SettingInterface
	New   func() any // fresh instance via reflect.New
	Meta  SettingMeta
}

var (
	regMu    sync.RWMutex
	settings = map[string]*Registration{}
)

// RegisterSetting registers a setting model under its table name.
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
