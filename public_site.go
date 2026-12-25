package gotail

import (
	"context"
	"fmt"
	"html/template"
	"path"

	"gotail.org/core/media"
	"gotail.org/core/page"
	"gotail.org/core/redirect"
	"gotail.org/core/snippet"
	"gotail.org/core/streamfield"
	"gotail.org/internal/site"
	"gotail.org/internal/together"
)

// mountPublicSite always mounts media and static files. It mounts pages, the sitemap and
// robots.txt only when a registered page type has a template.
func (a *App) mountPublicSite() {
	h := site.New(site.Options{
		DB:        a.db,
		Pages:     a.pages,
		Media:     a.mediaStore,
		StaticDir: a.cfg.StaticDir,
		Embed:     a.cfg.Embed,
		Funcs:     a.cfg.TemplateFuncs,
		Favicon:   adminFavicon(),
		Redirects: a.Redirects(),
		Cache:     a.appCache,
		Logger:    a.logger,
		Visits:    a.newVisit,
	})
	if page.AnyPublicTemplate() {
		h.Register(a.mux)
		a.publicSite.Store(true)
	} else {
		h.RegisterAssets(a.mux)
	}
	a.siteH = h
	site.UseDefault(h)
	// Process-wide: what a template prints has no request context.
	streamfield.SetDefaultResolvers(streamfield.Resolvers{
		Media:        a.mediaStore.Rendition,
		Document:     a.resolveDocument,
		Snippet:      a.renderSnippet,
		Page:         a.resolvePage,
		PageInfo:     a.resolvePageInfo,
		DocumentType: a.resolveDocumentType,
		ImageType:    a.resolveImageType,
		Block:        h.RenderBlock,
		Context:      a.blockContext,
		Announce:     a.readTogether,
	})
}

// HasPublicSite reports whether a page type has a template, so that Setup mounted the site.
func (a *App) HasPublicSite() bool { return a.publicSite.Load() }

// SiteRoot returns the default site and the page that serves "/" for it. A project with
// several sites uses page.Store.SiteForHost instead.
func (a *App) SiteRoot(ctx context.Context) (*page.Site, *page.BasePage, error) {
	site, err := a.pages.FindDefaultSite(ctx)
	if err != nil {
		return nil, nil, err
	}
	root, err := a.pages.GetPage(ctx, site.RootPageID)
	if err != nil {
		return nil, nil, err
	}
	return site, root, nil
}

// Redirects returns the redirect store, or nil when Config.DisableRedirects is set.
func (a *App) Redirects() *redirect.Store {
	if a.cfg.DisableRedirects {
		return nil
	}
	return redirect.NewStore(a.db)
}

func (a *App) resolvePage(ctx context.Context, id uint) (url, title string, err error) {
	var base page.BasePage
	if err := together.First(a.db.WithContext(ctx), &base, id); err != nil || !base.Live {
		return "", "", fmt.Errorf("page %d is not live", id)
	}
	return base.URL(), base.Title, nil
}

func (a *App) resolvePageInfo(ctx context.Context, id uint) (string, bool, error) {
	var base page.BasePage
	if err := together.First(a.db.WithContext(ctx), &base, id); err != nil {
		return "", false, err
	}
	return base.ContentType, base.Live, nil
}

func (a *App) resolveDocument(ctx context.Context, id uint) (string, string, error) {
	m := media.NewDocument()
	if err := together.First(a.db.WithContext(ctx), m, id); err != nil {
		return "", "", err
	}
	return m.Base().URL(), m.Base().Title, nil
}

func (a *App) resolveDocumentType(ctx context.Context, id uint) (string, error) {
	m := media.NewDocument()
	err := together.First(a.db.WithContext(ctx), m, id)
	return path.Ext(m.Base().File), err
}

func (a *App) resolveImageType(ctx context.Context, id uint) (string, error) {
	m := media.NewImage()
	err := together.First(a.db.WithContext(ctx), m, id)
	return path.Ext(m.Base().File), err
}

func (a *App) renderSnippet(_ context.Context, table string, id uint) (template.HTML, error) {
	row, err := snippet.Find(table, id)
	if err != nil {
		return "", err
	}
	if out, found, err := a.siteH.RenderSnippet(table, row); found {
		return out, err
	}
	return snippet.RenderHTML(row), nil
}

func (a *App) readTogether(kind string, ids []uint) {
	table, ok := map[string]string{"page": page.BasePage{}.TableName(), "image": media.ImageTable(), "document": media.DocumentTable()}[kind]
	if !ok {
		table = kind // of a snippet
	}
	together.Note(a.db, table, ids)
}
