package gotail

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"reflect"
	"time"

	"gorm.io/gorm"

	"gotail.org/core/page"
	"gotail.org/core/setting"
	"gotail.org/core/snippet"
	"gotail.org/internal/formfield"
	"gotail.org/internal/lookup"
	"gotail.org/internal/migrate"
)

// RegisterPageType registers a page type. All types have to be registered before Setup.
func (a *App) RegisterPageType(p page.PageInterface) {
	formfield.CheckMethods(p, reflect.TypeFor[withContext]())
	formfield.CheckMethods(p, reflect.TypeFor[withPost]())
	a.beforeSetup("RegisterPageType", p)
	page.RegisterPageType(p)
}

func (a *App) RegisterSnippet(s snippet.SnippetInterface) {
	a.beforeSetup("RegisterSnippet", s)
	snippet.RegisterSnippet(s)
}

func (a *App) RegisterSetting(s setting.SettingInterface) {
	a.beforeSetup("RegisterSetting", s)
	setting.RegisterSetting(s)
}

func (a *App) beforeSetup(name string, v any) {
	if a.setupDone.Load() {
		panic(fmt.Sprintf("gotail: app.%s(%T) has to come before app.Setup(), which makes the tables", name, v))
	}
}

// Setup migrates the tables of the registered types, prepares the page tree and the
// default site, and mounts the admin. The public site is mounted only when a registered
// page type has a template. Register every type first; a second call does nothing.
func (a *App) Setup() {
	if !a.setupDone.CompareAndSwap(false, true) {
		return
	}

	if err := migrate.OneAtATime(a.db, a.setup); err != nil {
		panic(fmt.Sprintf("gotail: %v", err))
	}
}

func (a *App) setup() error {
	if err := checkTables(); err != nil {
		return err
	}
	var models []any
	for _, reg := range snippet.AllSnippets() {
		models = append(models, reg.Proto)
	}
	for _, reg := range setting.AllSettings() {
		models = append(models, reg.Proto)
	}
	for _, m := range models {
		if err := migrate.Tables(a.db, m); err != nil {
			return fmt.Errorf("migrating %T: %w", m, err)
		}
	}
	if err := page.MigrateExtras(a.db); err != nil {
		return err
	}
	if err := a.ensureRootAndSite(); err != nil {
		return err
	}

	a.watchContentForSearch()
	a.rebuildSearchIndex()

	a.mediaStore.SetLogger(a.logger)
	a.mountAdmin()
	a.mountPublicSite()
	return nil
}

// ensureRootAndSite gives an empty page tree its abstract root, a published homepage and
// a default site. API-only projects need them too: page URLs are measured from the site.
func (a *App) ensureRootAndSite() error {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	registerRootPageType()
	root, err := a.pages.EnsureAbstractRoot(ctx)
	if err != nil {
		return err
	}

	var home page.BasePage
	err = lookup.First(a.db.WithContext(ctx).Where("depth = 1"), &home)
	if errors.Is(err, gorm.ErrRecordNotFound) {
		homeType := bootstrapPageType()
		if homeType == "" {
			return nil // no page type is registered, so there is no homepage to create
		}
		p, err := page.NewPageInstance(homeType)
		if err != nil {
			return err
		}
		base := p.GetBasePage()
		base.Title, base.Slug = "Home", "home"
		if err := a.pages.CreatePage(ctx, root, p); err != nil {
			return err
		}
		if err := a.pages.Publish(ctx, p); err != nil {
			return err
		}
		home.ID = base.ID
	} else if err != nil {
		return err
	}
	return a.pages.EnsureDefaultSite(ctx, hostFromBaseURL(a.cfg.BaseURL), home.ID)
}

// registerRootPageType registers the abstract root once per process: a process may build
// several apps, and registering a type twice panics.
func registerRootPageType() {
	if _, ok := page.LookupPageType(page.RootPageContentType); ok {
		return
	}
	page.RegisterPageType(&page.RootPage{})
}

// bootstrapPageType picks the type of the first homepage: the first registered type with
// a template, or else the first registered type.
func bootstrapPageType() string {
	first := ""
	for _, t := range page.PageTypesInRegistrationOrder() {
		if t == page.RootPageContentType {
			continue
		}
		if first == "" {
			first = t
		}
		if page.HasTemplate(t) {
			return t
		}
	}
	return first
}

// hostFromBaseURL returns the hostname of a base URL, or "localhost" without one.
func hostFromBaseURL(baseURL string) string {
	if u, err := url.Parse(baseURL); err == nil && u.Hostname() != "" {
		return u.Hostname()
	}
	return "localhost"
}
