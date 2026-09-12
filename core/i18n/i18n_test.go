package i18n_test

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/gotailhq/gotails/core/i18n"
)

func testCatalog(t *testing.T) *i18n.MessageCatalog {
	t.Helper()
	return i18n.NewMessageCatalog(map[string]map[string]string{
		"en": {"admin.save": "Save", "admin.hello": "Hello %s"},
		"fr": {"admin.save": "Enregistrer"},
	})
}

func TestTranslate(t *testing.T) {
	c := testCatalog(t)

	if got := c.Translate("en", "admin.save"); got != "Save" {
		t.Errorf("en = %q", got)
	}
	if got := c.Translate("fr", "admin.save"); got != "Enregistrer" {
		t.Errorf("fr = %q", got)
	}
	// Fallback to default locale.
	if got := c.Translate("fr", "admin.hello", "GoTail"); got != "Hello GoTail" {
		t.Errorf("fallback = %q", got)
	}
	// Unknown key returns the key itself.
	if got := c.Translate("en", "missing.key"); got != "missing.key" {
		t.Errorf("unknown key = %q", got)
	}

	locales := c.Locales()
	if len(locales) != 2 || locales[0] != "en" || locales[1] != "fr" {
		t.Errorf("Locales = %v", locales)
	}
	if !c.HasLocale("fr") || c.HasLocale("de") {
		t.Error("HasLocale wrong")
	}
}

func TestLoadCatalogFromJSON(t *testing.T) {
	path := filepath.Join(t.TempDir(), "catalog.json")
	content := `{"en":{"a":"A"},"es":{"a":"A-es"}}`
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	c, err := i18n.LoadCatalogFromJSON(path)
	if err != nil {
		t.Fatal(err)
	}
	if got := c.Translate("es", "a"); got != "A-es" {
		t.Errorf("es = %q", got)
	}
}

func TestNegotiateLanguage(t *testing.T) {
	avail := []string{"en", "fr", "de"}

	// Explicit preference wins.
	if got := i18n.NegotiateLanguage("fr", "en-US,en;q=0.9", avail, "en"); got != "fr" {
		t.Errorf("pref = %q", got)
	}
	// Preference not available -> Accept-Language.
	if got := i18n.NegotiateLanguage("ja", "de-DE,de;q=0.9,en;q=0.5", avail, "en"); got != "de" {
		t.Errorf("accept = %q", got)
	}
	// Region tag matches base locale.
	if got := i18n.NegotiateLanguage("", "fr-CA,fr;q=0.9", avail, "en"); got != "fr" {
		t.Errorf("region = %q", got)
	}
	// Nothing matches -> default.
	if got := i18n.NegotiateLanguage("", "ja-JP", avail, "en"); got != "en" {
		t.Errorf("default = %q", got)
	}
	// Empty everything -> default.
	if got := i18n.NegotiateLanguage("", "", avail, "fr"); got != "fr" {
		t.Errorf("empty = %q", got)
	}
}

func TestVariant(t *testing.T) {
	v, err := i18n.NewVariant(42, "fr", "accueil")
	if err != nil {
		t.Fatal(err)
	}
	if v.BaseID != 42 || v.Locale != "fr" {
		t.Errorf("variant = %+v", v)
	}
	if got := v.URLSegment(); got != "/fr/accueil" {
		t.Errorf("URLSegment = %q", got)
	}

	v2, err := i18n.NewVariant(42, "en-US", "")
	if err != nil {
		t.Fatal(err)
	}
	if got := v2.URLSegment(); got != "/en-US" {
		t.Errorf("URLSegment = %q", got)
	}

	if _, err := i18n.NewVariant(1, "not-a-locale!!", ""); err == nil {
		t.Error("invalid locale accepted")
	}
	if _, err := i18n.NewVariant(1, "", "x"); err == nil {
		t.Error("empty locale accepted")
	}
}
