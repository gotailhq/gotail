package setting_test

import (
	"context"
	"errors"
	"testing"

	"gorm.io/gorm"

	"github.com/gotailhq/gotail/core/setting"
	"github.com/gotailhq/gotail/internal/testutil"
)

type demoSettings struct {
	ID           uint   `gorm:"primaryKey"`
	ContactEmail string `gorm:"size:255" json:"contact_email"`
	FooterText   string `gorm:"type:text" json:"footer_text"`
	Enabled      bool   `json:"enabled"`
}

func (demoSettings) TableName() string   { return "test_settings" }
func (demoSettings) DisplayName() string { return "Demo settings" }
func (demoSettings) Meta() setting.SettingMeta {
	return setting.SettingMeta{Description: "One editable row of project values"}
}
func (demoSettings) Defaults() map[string]any { return nil }

type badDefaultSettings struct {
	ID      uint `gorm:"primaryKey"`
	Enabled bool `json:"enabled"`
}

func (badDefaultSettings) TableName() string         { return "bad_default_settings" }
func (badDefaultSettings) DisplayName() string       { return "Bad Default settings" }
func (badDefaultSettings) Meta() setting.SettingMeta { return setting.SettingMeta{} }

// A default for a field the model does not have.
func (badDefaultSettings) Defaults() map[string]any { return map[string]any{"nope": true} }

func TestRegistryRejectsBadDefaults(t *testing.T) {
	setting.ResetSettings()
	defer setting.ResetSettings()
	defer func() {
		if recover() == nil {
			t.Fatal("expected panic for unknown Defaults key")
		}
	}()
	setting.RegisterSetting(badDefaultSettings{})
}

func TestRegistry(t *testing.T) {
	setting.ResetSettings()

	reg := setting.RegisterSetting(demoSettings{})
	if reg.Meta.Icon != "" {
		t.Fatalf("icon should be empty when not registered: %q", reg.Meta.Icon)
	}
	if reg.Meta.DisableIcon || reg.Meta.Direct {
		t.Fatalf("flags should default to false: %+v", reg)
	}
	if reg == nil || reg.Proto.TableName() != "test_settings" {
		t.Fatalf("unexpected registration: %+v", reg)
	}
	fresh := reg.New()
	if _, ok := fresh.(*demoSettings); !ok {
		t.Fatalf("factory returned %T, want *demoSettings", fresh)
	}

	if _, ok := setting.LookupSetting("test_settings"); !ok {
		t.Fatal("LookupSetting missed a registered table")
	}
	if _, ok := setting.LookupSetting("nope"); ok {
		t.Fatal("LookupSetting found an unregistered table")
	}

	all := setting.AllSettings()
	if len(all) != 1 || all[0].Proto.DisplayName() != "Demo settings" {
		t.Fatalf("AllSettings = %+v", all)
	}

	setting.ResetSettings()
	if _, ok := setting.LookupSetting("test_settings"); ok {
		t.Fatal("ResetSettings did not clear the registry")
	}
}

func TestRegistryDuplicatePanics(t *testing.T) {
	setting.ResetSettings()
	defer func() {
		if recover() == nil {
			t.Fatal("RegisterSetting with a duplicate table should panic")
		}
	}()
	setting.RegisterSetting(demoSettings{})
	setting.RegisterSetting(demoSettings{})
}

func TestStoreSingleton(t *testing.T) {
	db := testutil.NewTestDB(t, &demoSettings{})
	ctx := context.Background()
	store := setting.NewStore[demoSettings](db)

	// No row yet: Get reports record-not-found.
	if _, err := store.Get(ctx); !errors.Is(err, gorm.ErrRecordNotFound) {
		t.Fatalf("Get on empty table: %v", err)
	}

	// First Save creates the singleton.
	first := &demoSettings{ContactEmail: "hello@example.com", FooterText: "Footer one", Enabled: true}
	if err := store.Save(ctx, first); err != nil {
		t.Fatalf("create save: %v", err)
	}
	got, err := store.Get(ctx)
	if err != nil {
		t.Fatalf("get after create: %v", err)
	}
	if got.ContactEmail != "hello@example.com" || !got.Enabled {
		t.Fatalf("stored row = %+v", got)
	}

	// Second Save updates the same row in place (no second row appears).
	second := &demoSettings{ContactEmail: "changed@example.com", FooterText: "Footer two"}
	if err := store.Save(ctx, second); err != nil {
		t.Fatalf("update save: %v", err)
	}
	got, err = store.Get(ctx)
	if err != nil {
		t.Fatalf("get after update: %v", err)
	}
	if got.ContactEmail != "changed@example.com" || got.FooterText != "Footer two" || got.Enabled {
		t.Fatalf("row after update = %+v (Enabled must keep its stored value)", got)
	}

	var count int64
	if err := db.Model(&demoSettings{}).Count(&count).Error; err != nil {
		t.Fatal(err)
	}
	if count != 1 {
		t.Fatalf("singleton row count = %d, want 1", count)
	}
}
