// Package setting provides the singleton-settings abstraction: a model
// registers itself as a setting and gains exactly one editable row, managed
// under Settings in the admin. Unlike snippets, a setting type is not a
// collection — there is at most one entry per registered type, so projects
// can store their own configuration values (contact details, footer text,
// feature flags) as structured, admin-editable data.
package setting

import (
	"fmt"
	"reflect"
	"sort"
	"sync"
)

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
