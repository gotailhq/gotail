package admin

import (
	"context"
	"errors"
	"net/http"
	"reflect"

	"gorm.io/gorm"

	"github.com/gotailhq/gotail/core/hooks"
	"github.com/gotailhq/gotail/core/setting"
	"github.com/gotailhq/gotail/internal/formfield"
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

// apiSettingTypes lists every registered setting type. icon is null for the default
// glyph, "" for none, or a URL. direct types have a sidebar entry of their own.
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

// settingInstance loads the setting's row, or its declared defaults until it is saved.
func (s *Server) settingInstance(ctx context.Context, reg *setting.Registration) (reflect.Value, error) {
	inst := reflect.ValueOf(reg.New()) // *T
	err := s.db.WithContext(ctx).First(inst.Interface()).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		formfield.SetDefaults(inst.Elem(), reg.Proto.Defaults())
		return inst, nil
	}
	return inst, err
}

// apiSettingGet returns the setting's form.
func (s *Server) apiSettingGet(w http.ResponseWriter, r *http.Request) {
	reg, ok := s.settingReg(w, r)
	if !ok {
		return
	}
	inst, err := s.settingInstance(r.Context(), reg)
	if err != nil {
		apiError(w, http.StatusInternalServerError, "loading setting: "+err.Error())
		return
	}
	writeJSON(w, http.StatusOK, H{
		"type_name":   reg.Proto.DisplayName(),
		"description": reg.Meta.Description,
		"fields":      modelExtraFields(inst.Interface(), nil),
	})
}

// apiSettingSave creates or updates the setting's single row from raw form values.
func (s *Server) apiSettingSave(w http.ResponseWriter, r *http.Request) {
	reg, ok := s.settingReg(w, r)
	if !ok {
		return
	}
	var vals map[string]string
	if err := decodeJSON(r, &vals); err != nil {
		apiError(w, http.StatusBadRequest, "invalid JSON body")
		return
	}
	ctx := r.Context()
	inst, err := s.settingInstance(ctx, reg)
	if err != nil {
		apiError(w, http.StatusInternalServerError, "loading setting: "+err.Error())
		return
	}
	if err := bindForm(inst, vals, nil, false); err != nil {
		formError(w, err)
		return
	}
	if err := hooks.Fire(ctx, hooks.HookBeforeSave, inst.Interface()); err != nil {
		apiError(w, http.StatusUnprocessableEntity, err.Error())
		return
	}
	if err := s.db.WithContext(ctx).Save(inst.Interface()).Error; err != nil {
		apiError(w, http.StatusInternalServerError, "saving setting: "+err.Error())
		return
	}
	s.searchSetting(ctx, reg.Proto.TableName())
	hooks.Fire(ctx, hooks.HookAfterSave, inst.Interface())
	writeJSON(w, http.StatusOK, H{"message": "Settings saved"})
}
