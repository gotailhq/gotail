package admin

import (
	"errors"
	"net/http"
	"reflect"

	"gorm.io/gorm"

	"github.com/gotailhq/gotail/core/hooks"
	"github.com/gotailhq/gotail/core/setting"
)

// settingReg looks up the setting registration for :table, answering 404.
func (s *Server) settingReg(w http.ResponseWriter, r *http.Request) (*setting.Registration, bool) {
	reg, ok := setting.LookupSetting(r.PathValue("table"))
	if !ok {
		apiError(w, http.StatusNotFound, "unknown setting type")
		return nil, false
	}
	return reg, true
}

// apiSettingTypes lists every registered setting type: the data the
// Settings page needs to build its project-settings directory. The icon is
// three-state: null when no icon was registered (the UI shows the section's
// default glyph), "" when the icon was explicitly disabled, and a
// /static/<path> URL when a custom icon was registered. direct marks types
// that get their own sidebar entry instead of being listed on the page.
func (s *Server) apiSettingTypes(w http.ResponseWriter, r *http.Request) {
	types := make([]H, 0, len(setting.AllSettings()))
	for _, reg := range setting.AllSettings() {
		var icon interface{} = nil
		switch {
		case reg.Meta.DisableIcon:
			icon = ""
		case reg.Meta.Icon != "":
			icon = "/static/" + reg.Meta.Icon
		}
		types = append(types, H{
			"table":        reg.Proto.TableName(),
			"display_name": reg.Proto.DisplayName(),
			"description":  reg.Meta.Description,
			"icon":         icon,
			"direct":       reg.Meta.Direct,
		})
	}
	writeJSON(w, http.StatusOK, H{"types": types})
}

// apiSettingGet returns the singleton form fields with the stored values.
// When no row exists yet (the setting has never been saved), declared defaults
// are pre-filled — the form still renders and the first save creates the row.
func (s *Server) apiSettingGet(w http.ResponseWriter, r *http.Request) {
	reg, ok := s.settingReg(w, r)
	if !ok {
		return
	}
	inst := reflect.ValueOf(reg.New()) // *T
	err := s.db.WithContext(r.Context()).First(inst.Interface()).Error
	if err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
		apiError(w, http.StatusInternalServerError, "loading setting: "+err.Error())
		return
	}
	if errors.Is(err, gorm.ErrRecordNotFound) {
		applyDefaults(reg.Proto.Defaults(), inst)
	}
	fields := make([]FieldView, 0)
	for _, f := range objectFields(inst) {
		fields = append(fields, fieldViewFromSpec(f))
	}
	writeJSON(w, http.StatusOK, H{
		"type_name":   reg.Proto.DisplayName(),
		"description": reg.Meta.Description,
		"fields":      fields,
	})
}

// apiSettingSave upserts the singleton from raw form values: it creates the
// row when none exists yet, otherwise updates it in place.
func (s *Server) apiSettingSave(w http.ResponseWriter, r *http.Request) {
	reg, ok := s.settingReg(w, r)
	if !ok {
		return
	}
	inst := reflect.ValueOf(reg.New()) // *T
	var vals map[string]string
	if err := decodeJSON(r, &vals); err != nil {
		apiError(w, http.StatusBadRequest, "invalid JSON body")
		return
	}
	if err := applyFormValues(inst, vals); err != nil {
		apiError(w, http.StatusBadRequest, err.Error())
		return
	}

	ctx := r.Context()
	// A hook that refuses the save stops it here, before the row is written.
	if err := hooks.Fire(ctx, hooks.HookBeforeSave, inst.Interface()); err != nil {
		apiError(w, http.StatusUnprocessableEntity, err.Error())
		return
	}
	// probe loads the existing row (if any) without touching the bound values.
	probe := reflect.ValueOf(reg.New()) // *T
	err := s.db.WithContext(ctx).First(probe.Interface()).Error
	switch {
	case errors.Is(err, gorm.ErrRecordNotFound):
		err = s.db.WithContext(ctx).Create(inst.Interface()).Error
	case err != nil:
		apiError(w, http.StatusInternalServerError, "saving setting: "+err.Error())
		return
	default:
		// Update the existing row in place, preserving its primary key and
		// timestamps.
		setting.CopyEditable(reflect.ValueOf(probe.Interface()).Elem(), reflect.ValueOf(inst.Interface()).Elem())
		err = s.db.WithContext(ctx).Save(probe.Interface()).Error
	}
	if err != nil {
		apiError(w, http.StatusInternalServerError, "saving setting: "+err.Error())
		return
	}
	s.searchSetting(ctx, reg.Proto.TableName())
	hooks.Fire(ctx, hooks.HookAfterSave, inst.Interface())
	writeJSON(w, http.StatusOK, H{"message": "Settings saved"})
}
