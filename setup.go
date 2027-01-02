package gotail

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"gorm.io/gorm"

	"gotail.org/core/auth"
	"gotail.org/core/hooks"
	"gotail.org/core/media"
	"gotail.org/core/page"
	"gotail.org/core/rbac"
	"gotail.org/core/setting"
	"gotail.org/core/snippet"
	"gotail.org/core/streamfield"
	"gotail.org/internal/admin"
	"gotail.org/internal/formfield"
	"gotail.org/internal/lookup"
	"gotail.org/internal/migrate"
	"gotail.org/internal/sectionctx"
	"gotail.org/internal/site"
	"gotail.org/internal/spa"
	"gotail.org/internal/tables"
	"gotail.org/internal/trash"
	"gotail.org/internal/update"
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

// RegisterAdminRoute mounts h under /admin/api/ext/<name>/, for accounts that have perm. name is one
// path segment. "POST <name>" answers that method only, which is right for whatever changes something.
func (a *App) RegisterAdminRoute(name string, perm rbac.Perm, h http.Handler) {
	if a.adminSrv != nil {
		a.adminSrv.HandleExtension(name, perm, h)
		return
	}
	a.extRoutes = append(a.extRoutes, extRoute{name: name, perm: perm, handler: h})
}

type extRoute struct {
	name    string
	perm    rbac.Perm
	handler http.Handler
}

// RegisterAdminScript loads script on every admin page. name is its file name.
func (a *App) RegisterAdminScript(name string, script []byte) { a.react.AddScript(name, script) }

// RegisterAdminStyle is RegisterAdminScript for a style sheet.
func (a *App) RegisterAdminStyle(name string, style []byte) { a.react.AddStyle(name, style) }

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
	if err := tables.Check(); err != nil {
		return err
	}
	lists, badType := tables.Lists(a.db)
	a.references.Know(lists)
	if err := migrate.AllOrNothing(a.db, func(db *gorm.DB) error {
		if badType == nil {
			if err := a.references.Stop(db); err != nil {
				return err
			}
		}
		if err := migrateRegistered(db); err != nil { // which says better what is wrong with a type
			return err
		}
		if badType != nil {
			return badType
		}
		return a.references.Keep(db)
	}); err != nil {
		return err
	}
	if err := a.ensureRootAndSite(); err != nil {
		return err
	}

	if err := a.warnUnregistered(); err != nil {
		return err
	}
	if err := admin.TryFilters(a.db); err != nil {
		return err
	}
	trash.UseDefault(!a.cfg.DisableTrash && a.hasTrash())

	a.search.Watch(a.open)
	a.fillSearch()

	a.mountAdmin()
	a.mountPublicSite()
	return nil
}

// hasTrash reports whether the project has a use for the trash bin: pages, or snippets that stay in their table when they are deleted.
func (a *App) hasTrash() bool {
	return page.AnyPageType() || slices.ContainsFunc(snippet.AllSnippets(), func(reg *snippet.Registration) bool { return trash.FieldOf(a.db, reg.Proto) != nil })
}

// migrateRegistered brings the tables of the project's types up to date.
func migrateRegistered(db *gorm.DB) error {
	if err := tables.MigrateReplaceable(db); err != nil {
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
		if err := migrate.Model(db, m, tables.Changed); err != nil {
			return fmt.Errorf("migrating %T: %w", m, err)
		}
	}
	return page.MigrateExtras(db)
}

func (a *App) fillSearch() {
	ctx, cancel := context.WithTimeout(a.open, 10*time.Minute)
	defer cancel()
	if err := a.search.Fill(ctx); err != nil {
		a.logger.Error("gotail: building the search index", "error", err)
	}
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
		home = *base
	} else if err != nil {
		return err
	}
	if _, err := a.pages.FindDefaultSite(ctx); errors.Is(err, page.ErrNoSite) && home.FirstPublishedAt == nil { // also when the first start was broken off here
		p, err := a.pages.GetDraft(ctx, home.ID)
		if err == nil {
			err = a.pages.Publish(ctx, p)
		}
		if err != nil {
			return err
		}
	}
	return a.pages.EnsureDefaultSite(ctx, hostFromBaseURL(a.cfg.BaseURL), home.ID)
}

// warnUnregistered says which page types are not registered although there are pages of them, which
// the site then answers with a 404, or although another type names them.
func (a *App) warnUnregistered() error {
	types := page.AllPageTypes()
	var missing []struct {
		ContentType string
		Pages       int
	}
	err := a.db.Model(&page.BasePage{}).Select("content_type, COUNT(*) AS pages").
		Where("content_type NOT IN ?", types).Group("content_type").Order("content_type").Find(&missing).Error
	if err != nil {
		return err
	}
	for _, m := range missing {
		a.logger.Warn("gotail: pages are not on the site, because their type is not registered", "type", m.ContentType, "pages", m.Pages)
	}
	for _, contentType := range types {
		p, _ := page.LookupPageType(contentType)
		for _, name := range slices.Concat(p.AllowedParentTypes(), p.AllowedChildTypes()) {
			if name != "" && !slices.Contains(types, name) {
				a.logger.Warn("gotail: a page type allows one that is not registered", "type", contentType, "names", name)
			}
		}
		a.warnOfReferences(p)
	}
	for _, reg := range snippet.AllSnippets() {
		a.warnOfReferences(reg.Proto)
	}
	for _, reg := range setting.AllSettings() {
		a.warnOfReferences(reg.Proto)
	}
	a.warnOfReferences(media.ImagePrototype())
	a.warnOfReferences(media.DocumentPrototype())
	a.warnOfReferences(auth.UserPrototype())
	return nil
}

// warnOfReferences names the fields of a model for which no editor could choose anything.
func (a *App) warnOfReferences(model any) {
	t := reflect.Indirect(reflect.ValueOf(model)).Type()
	for _, f := range formfield.Of(t) {
		to := formfield.One(f.Type)
		if ref, ok := reflect.Zero(to).Interface().(interface{ SnippetTable() string }); ok {
			if _, known := snippet.LookupSnippet(ref.SnippetTable()); !known {
				a.logger.Warn("gotail: a field refers to a snippet type that is not registered", "field", t.String()+"."+f.Name, "type", to)
			}
		}
		if ref, ok := reflect.Zero(to).Interface().(interface{ PageTypes() []string }); ok {
			for _, contentType := range ref.PageTypes() {
				if _, known := page.LookupPageType(contentType); !known {
					a.logger.Warn("gotail: a field refers to a page type that is not registered", "field", t.String()+"."+f.Name, "type", contentType)
				}
			}
		}
		if stream, ok := reflect.Zero(to).Interface().(streamfield.DescribableSchema); ok {
			for _, b := range stream.AllowedBlocks() {
				a.warnOfChoosers(t.String()+"."+f.Name+"."+b.Type(), streamfield.DescribeBlock(b))
			}
		}
	}
}

// warnOfChoosers is warnOfReferences for what is in a block.
func (a *App) warnOfChoosers(at string, v streamfield.BlockView) {
	if v.SnippetTable != "" {
		if _, known := snippet.LookupSnippet(v.SnippetTable); !known {
			a.logger.Warn("gotail: a block refers to a snippet type that is not registered", "block", at, "type", v.SnippetTable)
		}
	}
	for _, contentType := range v.PageTypes {
		if _, known := page.LookupPageType(contentType); !known {
			a.logger.Warn("gotail: a block refers to a page type that is not registered", "block", at, "type", contentType)
		}
	}
	for _, f := range v.Fields {
		a.warnOfChoosers(at+"."+f.Name, f.Block)
	}
	for _, inner := range v.Allowed {
		a.warnOfChoosers(at+"."+inner.Type, inner)
	}
}

// registerRootPageType registers the abstract root once per process: a process may build
// several apps, and registering a type twice panics.
func registerRootPageType() {
	if _, ok := page.LookupPageType(page.RootPageContentType); ok {
		return
	}
	page.RegisterPageType(&page.RootPage{})
}

// bootstrapPageType picks the type of the first homepage: the first registered type that may be
// at the top level and has a template, or else the first that may be there. When there is none,
// it is any type, and the start ends with the reason.
func bootstrapPageType() string {
	types := page.ChildTypes(page.RootPageContentType)
	if len(types) == 0 {
		types = slices.DeleteFunc(page.PageTypesInRegistrationOrder(), func(t string) bool { return t == page.RootPageContentType })
	}
	if i := slices.IndexFunc(types, page.HasTemplate); i >= 0 {
		return types[i]
	}
	if len(types) > 0 {
		return types[0]
	}
	return ""
}

// hostFromBaseURL returns the hostname of a base URL, or "localhost" without one.
func hostFromBaseURL(baseURL string) string {
	if u, err := url.Parse(baseURL); err == nil && u.Hostname() != "" {
		return u.Hostname()
	}
	return "localhost"
}

// mountAdmin mounts the JSON API of the admin, and the React app that uses it.
func (a *App) mountAdmin() {
	options := admin.Options{
		Mux:       a.mux,
		DB:        a.db,
		Sessions:  a.sessions,
		Enforcer:  a.enforcer,
		Pages:     a.pages,
		Media:     a.mediaStore,
		Search:    a.search,
		Redirects: !a.cfg.DisableRedirects,
		Logger:    a.logger,
		SiteName:  a.cfg.SiteName,
		Version:   update.Running(),
		// Over plain HTTP a browser would not send a Secure cookie back.
		SecureCookies:         strings.HasPrefix(strings.ToLower(a.cfg.BaseURL), "https://"),
		DisableAudit:          a.cfg.DisableAudit,
		TrashDays:             a.cfg.TrashRetentionDays,
		RevisionMax:           a.cfg.RevisionMaxPerObject,
		LoginRateLimitMax:     a.cfg.LoginRateLimitMax,
		DisableLoginRateLimit: a.cfg.DisableLoginRateLimit,
	}
	if a.previewAt != nil {
		options.PreviewURL = a.previewOf
	}
	// The tests of a project ask nobody.
	if options.Version != "" && !a.cfg.DisableUpdateCheck && !testing.Testing() {
		options.Updates = update.NewCheck(options.Version)
	}
	a.adminSrv = admin.NewServer(options)
	a.adminSrv.Watch(a.open)
	for _, r := range a.extRoutes {
		a.adminSrv.HandleExtension(r.name, r.perm, r.handler)
	}
	a.extRoutes = nil

	a.mux.Handle("/admin/", a.react)
	a.mux.Handle("/admin", a.react)
}

// mountPublicSite always mounts media and static files. It mounts pages, the sitemap and
// robots.txt only when a registered page type has a template.
func (a *App) mountPublicSite() {
	h := site.New(site.Options{
		DB:        a.db,
		Pages:     a.pages,
		Media:     a.mediaStore,
		StaticDir: a.cfg.StaticDir,
		Embed:     embedded,
		Funcs:     a.cfg.TemplateFuncs,
		Favicon:   spa.Favicon(),
		Redirects: !a.cfg.DisableRedirects,
		Cache:     a.appCache,
		Logger:    a.logger,
		Visits:    a.newVisit,
	})
	if page.AnyPublicTemplate() {
		h.Register(a.mux)
		a.publicSite.Store(true)
		a.beFirst = h.BeFirst
		online := func(ctx context.Context, p *page.BasePage) error {
			if a.open.Err() == nil && !sectionctx.IsBack(ctx) { // what comes out of the trash bin still has its pictures
				h.Fresh(p)
			}
			return nil
		}
		hooks.AfterPublish(online)
		hooks.AfterUpdate(online)
		// Code may delete a picture that a page shows, or bring it back, and a page is kept for a minute.
		changed := func(ctx context.Context, _ any) error {
			if a.open.Err() == nil {
				a.pages.ReloadSites(ctx)
			}
			return nil
		}
		shown := []any{media.ImagePrototype(), media.DocumentPrototype(), auth.UserPrototype()}
		hooks.AfterSave(changed, shown...)
		hooks.AfterDelete(changed, shown...)
	} else {
		h.RegisterAssets(a.mux)
	}
	site.UseDefault(h)
	resolvers := h.Resolvers()
	resolvers.Context = a.blockContext
	streamfield.SetDefaultResolvers(resolvers) // process-wide: what a template prints has no request context
}

// previewOf is Config.PreviewURL for a page. A path is one of the site that the page is on.
// Only a route in Mux is wherever the admin is.
func (a *App) previewOf(p *page.BasePage) *url.URL {
	if a.previewAt.Host != "" || a.cfg.BaseURL == "" || a.hasPreviewRoute() {
		return a.previewAt
	}
	origin := cmp.Or(p.Site().Origin, strings.TrimRight(a.cfg.BaseURL, "/"))
	at, err := url.Parse(origin + a.previewAt.String())
	if err != nil {
		return a.previewAt
	}
	return at
}

// previewOrigins are the addresses besides the admin's own that it shows previews from.
func (a *App) previewOrigins() []string {
	if a.previewAt == nil {
		return nil
	}
	if a.previewAt.Host != "" {
		return []string{a.cfg.PreviewURL}
	}
	if a.cfg.BaseURL == "" || a.hasPreviewRoute() {
		return nil
	}
	sites, err := a.pages.SiteTrees(context.Background())
	if err != nil {
		a.logger.Error("gotail: reading the sites for previews", "error", err)
	}
	origins := []string{a.cfg.BaseURL}
	for _, site := range sites {
		origins = append(origins, site.Origin)
	}
	return origins
}

func (a *App) hasPreviewRoute() bool {
	_, route := a.mux.Handler(&http.Request{Method: http.MethodGet, URL: a.previewAt})
	return route != "" && (route != "/" || !a.publicSite.Load())
}
