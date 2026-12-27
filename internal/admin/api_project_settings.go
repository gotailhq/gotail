package admin

import (
	"context"
	"errors"
	"net/http"

	"gorm.io/gorm"

	"gotail.org/core/hooks"
	"gotail.org/core/page"
	"gotail.org/core/rbac"
	"gotail.org/core/setting"
	"gotail.org/internal/formfield"
	"gotail.org/internal/lookup"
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

// typeEntry is one snippet or setting type, for the sidebar and the overviews.
type typeEntry struct {
	Table       string `json:"table"`
	DisplayName string `json:"display_name"`
	Description string `json:"description,omitempty"`
	// Icon is a URL, null for the default glyph, or "" for none.
	Icon   any  `json:"icon"`
	Direct bool `json:"direct"` // has a sidebar entry of its own
	// Pickable is set for snippets that a field or a block of other content takes.
	Pickable bool   `json:"pickable,omitempty"`
	Count    *int64 `json:"count,omitempty"`
}

func iconOf(file string, none bool) any {
	switch {
	case none:
		return ""
	case file != "":
		return "/static/" + file
	}
	return nil
}

func (s *Server) apiSettingTypes(w http.ResponseWriter, r *http.Request) {
	types := []typeEntry{}
	for _, reg := range setting.AllSettings() {
		types = append(types, typeEntry{
			Table:       reg.Proto.TableName(),
			DisplayName: reg.Proto.DisplayName(),
			Description: reg.Meta.Description,
			Icon:        iconOf(reg.Meta.Icon, reg.Meta.DisableIcon),
			Direct:      reg.Meta.Direct,
		})
	}
	writeJSON(w, http.StatusOK, H{"types": types})
}

// apiSettings says which of the admin's own sections the account may open, and which GoTail is running.
func (s *Server) apiSettings(w http.ResponseWriter, r *http.Request) {
	canView := s.can(r, rbac.PermSettingsView)
	out := H{
		"sites":     canView && page.AnyPageType(),
		"groups":    canView,
		"redirects": canView && page.AnyPageType() && s.Redirects != nil,
		"trash":     s.hasTrash && len(s.trashKinds(r)) > 0,
		"audit":     s.can(r, rbac.PermAuditView) && !s.DisableAudit,
	}
	if canView {
		out["version"] = s.Version
	}
	writeJSON(w, http.StatusOK, out)
}

// settingInstance loads the setting's row, or its declared defaults until it is saved.
func (s *Server) settingInstance(ctx context.Context, reg *setting.Registration) (any, error) {
	inst := reg.New()
	err := lookup.First(s.DB.WithContext(ctx), inst)
	if errors.Is(err, gorm.ErrRecordNotFound) {
		formfield.SetDefaults(inst, reg.Defaults())
		if key, err := lookup.KeyOf(reg.Proto); err == nil {
			key.Set(inst, 1) // so that two first saves at once make one row
		}
		return inst, nil
	}
	return inst, err
}

func (s *Server) apiSettingGet(w http.ResponseWriter, r *http.Request) {
	reg, ok := s.settingReg(w, r)
	if !ok {
		return
	}
	inst, err := s.settingInstance(r.Context(), reg)
	if err != nil {
		s.fail(w, r, "loading setting", err)
		return
	}
	writeJSON(w, http.StatusOK, H{
		"type_name":   reg.Proto.DisplayName(),
		"description": reg.Meta.Description,
		"fields":      modelExtraFields(inst, nil),
	})
}

// apiSettingSave creates or updates the setting's single row from raw form values.
func (s *Server) apiSettingSave(w http.ResponseWriter, r *http.Request) {
	reg, ok := s.settingReg(w, r)
	if !ok {
		return
	}
	auditObject(r, "settings", 0, reg.Proto.DisplayName())
	var vals map[string]string
	if !s.readJSON(w, r, &vals) {
		return
	}
	ctx := r.Context()
	inst, err := s.settingInstance(ctx, reg)
	if err != nil {
		s.fail(w, r, "loading setting", err)
		return
	}
	if err := bindForm(inst, vals, nil, false); err != nil {
		s.saveError(w, r, err)
		return
	}
	if err := hooks.Fire(ctx, hooks.HookBeforeSave, inst); err != nil {
		s.saveError(w, r, err)
		return
	}
	if err := saveForm(s.DB.WithContext(ctx), inst); err != nil {
		s.saveError(w, r, err)
		return
	}
	s.searchSetting(ctx, reg.Proto.TableName())
	hooks.Fire(ctx, hooks.HookAfterSave, inst)
	writeJSON(w, http.StatusOK, H{"message": "Settings saved"})
}
