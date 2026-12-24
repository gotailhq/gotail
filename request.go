package gotail

import (
	"context"
	"errors"
	"net/http"
	"reflect"
	"sync"
	"sync/atomic"

	"gorm.io/gorm"

	"github.com/gotailhq/gotail/core/auth"
	"github.com/gotailhq/gotail/core/media"
	"github.com/gotailhq/gotail/core/page"
	"github.com/gotailhq/gotail/core/streamfield"
	"github.com/gotailhq/gotail/site"
)

// Request is a visit, with all that the app has. The GetContext of a page type or a block gets
// it, and returns what {{.}} is in the template: usually a struct that embeds the page.
type Request struct {
	app   *App
	http  *http.Request
	site  page.SiteTree
	user  func() auth.UserModel
	asked atomic.Uint32 // for whom the answer is, as bits of site.Audience
}

// RequestOf is for a route of your own.
func RequestOf(r *http.Request) *Request {
	app := GetApp()
	where, err := app.pages.SiteForHost(r.Context(), r.Host)
	if err != nil && !errors.Is(err, page.ErrNoSite) {
		app.logger.Error("gotail: reading the site of a request", "error", err)
	}
	return app.newRequest(r, where)
}

func (a *App) newRequest(r *http.Request, where page.SiteTree) *Request {
	return &Request{app: a, http: r, site: where, user: sync.OnceValue(func() auth.UserModel {
		user, err := auth.UserOf(r)
		if err != nil {
			a.logger.Error("gotail: reading who is signed in", "error", err)
		}
		return user
	})}
}

// User is who is signed in, or nil. The page is then not kept for other visitors.
func (r *Request) User() auth.UserModel {
	user := r.user()
	if user == nil {
		r.asked.Or(uint32(site.SignedOut))
	} else {
		r.asked.Or(uint32(site.OneVisitor))
	}
	return user
}

// HTTP has the address, the form and the cookies. A page that asks for it is never kept.
func (r *Request) HTTP() *http.Request {
	r.asked.Or(uint32(site.OneVisitor))
	return r.http
}

// Site is where the visitor is. db.Scopes(request.Site().Pages) finds only its pages.
func (r *Request) Site() page.SiteTree { return r.site }

func (r *Request) DB() *gorm.DB { return r.app.DB().WithContext(visit{r}.In(context.Background())) }

func (r *Request) Config() Config      { return r.app.Config() }
func (r *Request) Pages() *page.Store  { return r.app.Pages() }
func (r *Request) Media() *media.Store { return r.app.Media() }

type withContext interface {
	GetContext(request *Request) (any, error)
}

type withPost interface {
	Post(request *Request) (any, error)
}

// Redirect is for GetContext and Post. They can return any other http.Handler too.
type Redirect string

func (to Redirect) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	http.Redirect(w, r, string(to), http.StatusSeeOther)
}

func contextOf(method func(*Request) (any, error), r *Request) (any, error) {
	out, err := method(r)
	if v := reflect.ValueOf(out); err == nil && v.Kind() == reflect.Struct {
		at := reflect.New(v.Type())
		at.Elem().Set(v)
		return at.Interface(), nil // so that a template can call methods with a pointer receiver
	}
	return out, err
}

type visit struct{ *Request }

func (a *App) newVisit(r *http.Request, where page.SiteTree) site.Visit {
	return visit{a.newRequest(r, where)}
}

type requestKey struct{}

func (v visit) In(ctx context.Context) context.Context {
	return context.WithValue(ctx, requestKey{}, v.Request)
}

func (v visit) Audience() site.Audience { return site.Audience(v.asked.Load()) }

func (v visit) Answer(p page.PageInterface, method string) func() (any, error) {
	ask := func(*Request) (any, error) { return nil, nil }
	switch method {
	case http.MethodGet, http.MethodHead:
		if own, ok := p.(withContext); ok {
			ask = own.GetContext
		}
	case http.MethodPost:
		own, ok := p.(withPost)
		if !ok {
			return nil
		}
		ask = own.Post
	default:
		return nil
	}
	return func() (any, error) {
		if out, err := contextOf(ask, v.Request); out != nil || err != nil {
			return out, err
		}
		return p, nil
	}
}

func (a *App) blockContext(ctx context.Context, b streamfield.Block) (any, bool, error) {
	own, ok := b.(withContext)
	if !ok {
		return nil, false, nil
	}
	r, ok := ctx.Value(requestKey{}).(*Request)
	if !ok {
		nobody, _ := http.NewRequestWithContext(ctx, http.MethodGet, "/", nil)
		r = RequestOf(nobody)
	}
	out, err := contextOf(own.GetContext, r)
	return out, true, err
}
