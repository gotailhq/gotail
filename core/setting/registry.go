// Package setting registers settings: models with at most one row, edited in the admin.
package setting

import (
	"fmt"
	"reflect"
	"sort"
	"sync"

	"github.com/gotailhq/gotail/internal/formfield"
)

// checkDefaults panics on a wrong Defaults entry, so a mistake fails at registration.
func checkDefaults(table string, t reflect.Type, defaults map[string]any) {
	for name, val := range defaults {
		f, ok := formfield.Find(t, name)
		if !ok {
			panic(fmt.Sprintf("setting: table %q Defaults lists unknown field %q", table, name))
		}
		if _, ok := formfield.Convert(f.Type, val); val != nil && !ok {
			panic(fmt.Sprintf("setting: table %q Defaults value %v for %q does not fit a %s", table, val, name, f.Type))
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

// SettingInterface is implemented by every setting model. It may have those of Optional too.
type SettingInterface interface {
	TableName() string
	DisplayName() string // Singular name for the admin, e.g. "Site settings"
}

type Optional interface {
	Meta() SettingMeta
	// Defaults fills the form until the first save, keyed by Go field name or json tag.
	Defaults() map[string]any
}

// Registration is a registered setting type.
type Registration struct {
	Proto SettingInterface
	New   func() any // fresh instance via reflect.New
	Meta  SettingMeta
}

func (r *Registration) Defaults() map[string]any {
	if m, ok := r.Proto.(interface{ Defaults() map[string]any }); ok {
		return m.Defaults()
	}
	return nil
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
	formfield.CheckEmbedded(t)
	formfield.CheckMethods(model, reflect.TypeFor[Optional]())
	reg := &Registration{
		Proto: model,
		New:   func() any { return reflect.New(t).Interface() },
	}
	if m, ok := model.(interface{ Meta() SettingMeta }); ok {
		reg.Meta = m.Meta()
	}
	checkDefaults(table, t, reg.Defaults())

	regMu.Lock()
	defer regMu.Unlock()
	if _, exists := settings[table]; exists {
		panic(fmt.Sprintf("setting: table %q already registered", table))
	}
	settings[table] = reg
	return reg
}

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
