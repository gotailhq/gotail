package admin

import (
	"errors"
	"net/http"
	"reflect"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"

	"github.com/gotailhq/gotail/core/setting"
)

// settingReg looks up the setting registration for :table, answering 404.
func (s *Server) settingReg(c *gin.Context) (*setting.Registration, bool) {
	reg, ok := setting.LookupSetting(c.Param("table"))
	if !ok {
		apiError(c, http.StatusNotFound, "unknown setting type")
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
func (s *Server) apiSettingTypes(c *gin.Context) {
	types := make([]gin.H, 0, len(setting.AllSettings()))
	for _, reg := range setting.AllSettings() {
		var icon interface{} = nil
		switch {
		case reg.Meta.DisableIcon:
			icon = ""
		case reg.Meta.Icon != "":
			icon = "/static/" + reg.Meta.Icon
		}
		types = append(types, gin.H{
			"table":        reg.Proto.TableName(),
			"display_name": reg.Proto.DisplayName(),
			"description":  reg.Meta.Description,
			"icon":         icon,
			"direct":       reg.Meta.Direct,
		})
	}
	c.JSON(http.StatusOK, gin.H{"types": types})
}

// apiSettingGet returns the singleton form fields with the stored values.
// When no row exists yet (the setting has never been saved), declared defaults
// are pre-filled — the form still renders and the first save creates the row.
func (s *Server) apiSettingGet(c *gin.Context) {
	reg, ok := s.settingReg(c)
	if !ok {
		return
	}
	inst := reflect.ValueOf(reg.New()) // *T
	err := s.db.WithContext(c.Request.Context()).First(inst.Interface()).Error
	if err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
		apiError(c, http.StatusInternalServerError, "loading setting: "+err.Error())
		return
	}
	if errors.Is(err, gorm.ErrRecordNotFound) {
		applyDefaults(reg.Proto.Defaults(), inst)
	}
	fields := make([]FieldView, 0)
	for _, f := range objectFields(inst) {
		fields = append(fields, fieldViewFromSpec(f))
	}
	c.JSON(http.StatusOK, gin.H{
		"type_name":   reg.Proto.DisplayName(),
		"description": reg.Meta.Description,
		"fields":      fields,
	})
}

// apiSettingSave upserts the singleton from raw form values: it creates the
// row when none exists yet, otherwise updates it in place.
func (s *Server) apiSettingSave(c *gin.Context) {
	reg, ok := s.settingReg(c)
	if !ok {
		return
	}
	inst := reflect.ValueOf(reg.New()) // *T
	var vals map[string]string
	if err := c.ShouldBindJSON(&vals); err != nil {
		apiError(c, http.StatusBadRequest, "invalid JSON body")
		return
	}
	if err := applyFormValues(inst, vals); err != nil {
		apiError(c, http.StatusBadRequest, err.Error())
		return
	}

	ctx := c.Request.Context()
	// probe loads the existing row (if any) without touching the bound values.
	probe := reflect.ValueOf(reg.New()) // *T
	err := s.db.WithContext(ctx).First(probe.Interface()).Error
	switch {
	case errors.Is(err, gorm.ErrRecordNotFound):
		err = s.db.WithContext(ctx).Create(inst.Interface()).Error
	case err != nil:
		apiError(c, http.StatusInternalServerError, "saving setting: "+err.Error())
		return
	default:
		// Update the existing row in place, preserving its primary key and
		// timestamps.
		setting.CopyEditable(reflect.ValueOf(probe.Interface()).Elem(), reflect.ValueOf(inst.Interface()).Elem())
		err = s.db.WithContext(ctx).Save(probe.Interface()).Error
	}
	if err != nil {
		apiError(c, http.StatusInternalServerError, "saving setting: "+err.Error())
		return
	}
	c.JSON(http.StatusOK, gin.H{"message": "Settings saved"})
}
