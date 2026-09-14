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

// SettingInterface marks a model as a project setting: one row, editable in
// the admin under Settings. The interface carries only metadata; all
// persistence goes through the generic Store.
type SettingInterface interface {
	TableName() string
	DisplayName() string // Singular name for the admin, e.g. "Site settings"
}

// Registration is a registered setting type: its prototype, a factory for
// fresh instances, and its admin metadata. Icon is a path relative to the
// project's static directory (PNG or SVG), served at /static/<icon>; when it
// is empty the admin shows the section's default glyph, and DisableIcon
// disables the row icon entirely. Direct gives the type its own entry in the
// sidebar's Site group instead of listing it on the Settings page.
type Registration struct {
	Proto       SettingInterface
	New         func() any // fresh instance via reflect.New
	Description string
	Icon        string
	DisableIcon bool
	Direct      bool
}

var (
	regMu    sync.RWMutex
	settings = map[string]*Registration{}
)

// RegisterSetting registers a setting model under its table name. The display
// name comes from the model's own DisplayName() method; description is the
// admin-facing one-liner (an empty string is fine); icon is an optional path
// relative to the project's static directory, served at /static/<icon> and
// shown next to the type in the Settings directory — when it is empty the
// section's default glyph is shown, and disableIcon disables the row icon
// entirely. direct gives the type its own sidebar entry instead of listing it
// on the Settings page. The factory allocates fresh instances via reflection,
// so the caller's prototype is never mutated by form operations.
func RegisterSetting(model SettingInterface, description string, icon string, disableIcon, direct bool) *Registration {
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
		Proto:       model,
		New:         func() any { return reflect.New(t).Interface() },
		Description: description,
		Icon:        icon,
		DisableIcon: disableIcon,
		Direct:      direct,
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
