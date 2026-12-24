package site

import (
	"context"
	"net/http"

	"github.com/gotailhq/gotail/core/page"
)

// Visit is a request as the app shows it to page types and blocks.
type Visit interface {
	In(ctx context.Context) context.Context
	// Answer is what p does for an HTTP method, or nil. It returns what the template gets.
	Answer(p page.PageInterface, method string) func() (any, error)
	Audience() Audience
}

// Audience is for whom a rendered page is. The parts of a page add up with "or".
type Audience uint32

const (
	Everybody  Audience = 0
	SignedOut  Audience = 1 // all who are not signed in
	OneVisitor Audience = 2
)

func (a Audience) key(page string) string {
	if a == SignedOut {
		return page + ":signed-out"
	}
	return page
}

func (h *Handler) UseVisits(f func(r *http.Request, site page.SiteTree) Visit) *Handler {
	h.visits = f
	return h
}

func (h *Handler) visit(r *http.Request, site page.SiteTree) Visit {
	if h.visits == nil {
		return anybody{}
	}
	return h.visits(r, site)
}

type anybody struct{}

func (anybody) In(ctx context.Context) context.Context { return ctx }
func (anybody) Audience() Audience                     { return Everybody }
func (anybody) Answer(p page.PageInterface, method string) func() (any, error) {
	if method != http.MethodGet && method != http.MethodHead {
		return nil
	}
	return func() (any, error) { return p, nil }
}
