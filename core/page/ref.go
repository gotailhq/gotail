package page

import (
	"context"
	"errors"
	"fmt"
	"html"
	"html/template"
	"slices"
	"strings"

	"gorm.io/gorm/clause"
	"gorm.io/gorm/schema"

	"gotail.org/internal/logs"
	"gotail.org/internal/plain"
)

// Ref is a reference to a page, stored as its ID. T says which pages an editor can choose:
//
//	Related *page.Ref[Story]    // those of one type
//	Teaser  *page.Ref[Linked]   // those of a few types, which the method Pages of Linked lists
//	Next    *page.Ref[page.Any] // all pages
//
// Only a page that is online can be chosen.
type Ref[T any] uint

// Any lets a Ref be any page.
type Any struct{}

func (Any) Pages() []PageInterface { return nil }

// protos are the page types that r can be, or none for any. T has to be a page type, or to have a list of them.
func (r Ref[T]) protos() (types []PageInterface, err error) {
	switch of := any(new(T)).(type) {
	case PageInterface:
		return []PageInterface{of}, nil
	case interface{ Pages() []PageInterface }:
		if types = of.Pages(); len(types) == 0 && any(*new(T)) != any(Any{}) {
			return nil, fmt.Errorf("page.Ref[%T]: its method Pages returns no page types: use page.Ref[page.Any] for all", *new(T))
		}
		return types, nil
	}
	return nil, fmt.Errorf("page.Ref[%T]: this is no page type, and it has no method Pages() []page.PageInterface that lists some", *new(T))
}

// Check says what is wrong with T.
func (r Ref[T]) Check() error {
	_, err := r.protos()
	return err
}

// PageTypes are the content types that r can have, or none for any. The admin recognizes Ref fields by this method.
func (r Ref[T]) PageTypes() (types []string) {
	protos, _ := r.protos()
	for _, proto := range protos {
		types = append(types, proto.ContentType())
	}
	return types
}

func (r Ref[T]) ID() uint { return uint(r) }

// QueryClauses is for GORM: a program without gotail.New has the database from here.
func (Ref[T]) QueryClauses(*schema.Field) []clause.Interface { return plain.Clauses() }

// Get is the page, of its own type. It is nil when none is chosen, and when it is not online:
//
//	{{with .Related.Get}}<a href="{{.URL}}">{{.Title}}</a>{{end}}
func (r Ref[T]) Get() (PageInterface, error) { return placed[T]{context.Background(), r}.Get() }

// HTML is a link to the page, or nothing when it is not online: {{.Related.HTML}}.
func (r Ref[T]) HTML() (template.HTML, error) { return placed[T]{context.Background(), r}.HTML() }

// For is r in a template, whose Get and HTML are the ones above. The blocks of the page then know who visits the one that shows it.
func (r Ref[T]) For(ctx context.Context) any { return placed[T]{ctx, r} }

type placed[T any] struct {
	ctx context.Context
	ref Ref[T]
}

func (r placed[T]) Get() (PageInterface, error) {
	if r.ref == 0 {
		return nil, nil
	}
	protos, err := r.ref.protos()
	if err != nil {
		return nil, err
	}
	if db := plain.DB(); db != nil {
		for _, proto := range protos {
			usePlainType(db, proto.ContentType(), protoType(proto))
		}
	}
	p, err := FindLive(r.ctx, uint(r.ref))
	if p == nil || err != nil {
		return nil, err
	}
	if types := r.ref.PageTypes(); len(types) > 0 && !slices.Contains(types, p.ContentType()) {
		logs.For(r.ctx).Warn("gotail page: a field refers to a page of a type that it does not allow, so it is left out",
			"id", uint(r.ref), "type", p.ContentType(), "allowed", strings.Join(types, ", "))
		return nil, nil
	}
	return p, nil
}

func (r placed[T]) HTML() (template.HTML, error) {
	p, err := r.Get()
	if p == nil || err != nil {
		return "", err
	}
	base := p.GetBasePage()
	if base.URL() == "" {
		return "", errors.New("page: it has no address, because it belongs to no site")
	}
	return template.HTML(fmt.Sprintf(`<a class="page-link" href="%s">%s</a>`, html.EscapeString(base.URL()), html.EscapeString(base.Title))), nil
}
