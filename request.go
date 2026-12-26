package gotail

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"reflect"
	"runtime/debug"
	"sync"
	"sync/atomic"

	"gorm.io/gorm"

	"gotail.org/core/auth"
	"gotail.org/core/media"
	"gotail.org/core/page"
	"gotail.org/core/streamfield"
	"gotail.org/internal/admin"
	"gotail.org/internal/logs"
	"gotail.org/internal/site"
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

// IsPreview reports whether an editor, or somebody with a link, only looks at the page.
func (r *Request) IsPreview() bool { return page.IsPreview(r.http.Context()) }

// Preview fills in the page that a link to Config.PreviewURL is about, as its editor has it
// in the form. It takes the content type and the token from the query of the request. A link
// that has ended gives page.ErrNotFound, and so does a page of another type.
func (r *Request) Preview(into page.PageInterface) error {
	contentType, token, _ := page.PreviewAsked(r.HTTP().URL)
	if contentType != into.ContentType() {
		return page.ErrNotFound
	}
	ctx := context.WithoutCancel(r.http.Context())
	found, err := r.app.pages.GetPreview(ctx, contentType, token)
	if err != nil {
		return err
	}
	if reflect.TypeOf(found) != reflect.TypeOf(into) {
		return fmt.Errorf("gotail: Preview needs a %T for %s, and got a %T", found, contentType, into)
	}
	shown := page.InPreview(page.Showing(context.Background(), found.GetBasePage().ID), found)
	streamfield.Bind(visit{r}.In(shown), found)
	r.http = r.http.WithContext(page.InPreview(r.http.Context(), nil))
	reflect.ValueOf(into).Elem().Set(reflect.ValueOf(found).Elem())
	return nil
}

// Render answers a route of your own with a template of the project, which has data as {{.}}.
func Render(w http.ResponseWriter, r *http.Request, path string, data any) {
	site.Render(w, r, path, data)
}

// Audit is for the handler of an admin route. It gives the entry in the audit log a text that
// people understand, and names and values if you like. Who did it and whether it worked is in
// the entry anyway.
//
//	gotail.Audit(r, "Sent the report", "to", "anna@example.com")
func Audit(r *http.Request, summary string, details ...any) { admin.Audit(r, summary, details...) }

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

func contextOf(method func(*Request) (any, error), r *Request) (out any, err error) {
	defer func() {
		if v := recover(); v != nil { // the visitor gets the page for errors, as after any other error
			logs.Default().Error(fmt.Sprintf("gotail: a method of the project panicked: %v\n%s", v, debug.Stack()))
			out, err = nil, fmt.Errorf("panic: %v", v)
		}
	}()
	out, err = method(r)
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
