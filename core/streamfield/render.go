package streamfield

import (
	"context"
	"errors"
	"fmt"
	"html/template"
	"reflect"
	"strings"

	"gotail.org/internal/inside"
	"gotail.org/internal/logs"
	"gotail.org/internal/together"
)

// RenderPublic renders the blocks in order. It leaves out those that fail and returns why.
func (s Schema[T]) RenderPublic(ctx context.Context) (template.HTML, error) {
	items, err := s.items()
	if err != nil {
		return "", err
	}
	return RenderItems(ctx, s.AllowedBlocks(), items)
}

// RenderItems is RenderPublic for the items of any block that holds others.
func RenderItems(ctx context.Context, allowed []Block, items []TypedBlock) (template.HTML, error) {
	var sb strings.Builder
	var failed []error
	fail := func(i int, err error) {
		failed = append(failed, fmt.Errorf("block %d (%s): %w", i+1, items[i].Type, err))
	}
	blocks := make([]Block, len(items))
	for i, item := range items {
		b, err := DecodeItem(allowed, item)
		if err != nil {
			fail(i, err)
		}
		blocks[i] = b
	}
	ctx = together.Announce(ctx, ResolversFrom(ctx).Announce, func(add func(kind string, id uint)) {
		for _, b := range blocks {
			refer(b, add)
		}
	})
	for i, b := range blocks {
		if b == nil {
			continue
		}
		out, err := Render(ctx, b)
		sb.WriteString(string(out))
		if err != nil {
			inside.EndAll(err)
			fail(i, err)
		}
	}
	return template.HTML(sb.String()), errors.Join(failed...)
}

// ReferringBlock is a block that shows stored records. The kind is "image", "document", "page" or the
// table of a snippet. The records of all blocks on a page are then read together, and not one by one.
// A struct whose fields are its form does not need the method.
type ReferringBlock interface {
	References(add func(kind string, id uint))
}

// ItemReferences is for any block that holds others.
func ItemReferences(allowed []Block, items []TypedBlock, add func(kind string, id uint)) {
	for _, item := range items {
		b, _ := DecodeItem(allowed, item)
		refer(b, add)
	}
}

// References names all records that the blocks show, see ReferringBlock.
func (s Schema[T]) References(add func(kind string, id uint)) {
	items, _ := s.items()
	ItemReferences(s.AllowedBlocks(), items, add)
}

// Render is the HTML of a block: from its template, or else its own.
func Render(ctx context.Context, b Block) (template.HTML, error) {
	if formOf(b) != nil {
		if reflect.ValueOf(b).Kind() != reflect.Pointer {
			b = cloneBlock(b)
		}
		bind(ctx, reflect.ValueOf(b).Elem()) // for the lists of blocks in it
	}
	if own := ResolversFrom(ctx).Block; own != nil {
		if out, found, err := own(ctx, b); found {
			return out, err
		}
	}
	if own, ok := b.(WithHTML); ok {
		return inside.OwnHTML(func() (template.HTML, error) { return own.RenderPublic(ctx) })
	}
	if path := TemplateOf(b); path != "" {
		return "", fmt.Errorf("its template %s is not there", path)
	}
	return "", errors.New("it has neither a method TemplatePath nor RenderPublic")
}

// Data is {{.}} in that template: the block, or what a method of it returns.
func Data(ctx context.Context, b Block) (any, error) {
	if own := ResolversFrom(ctx).Context; own != nil {
		if data, found, err := own(ctx, b); found {
			return data, err
		}
	}
	if d, ok := b.(interface {
		TemplateData(ctx context.Context) (any, error)
	}); ok {
		return d.TemplateData(ctx)
	}
	return b, nil
}

// In sets the context that HTML gives to the blocks. HTML is empty once that is done.
func (s *Schema[T]) In(ctx context.Context) {
	if s.asked == nil {
		return // it was not read, and has to stay empty for an Updates
	}
	s.ctx = ctx
	list, _ := s.asked.blocks()
	for _, b := range list {
		bindBlock(ctx, b)
	}
}

// bindBlock is for the lists of blocks in b.
func bindBlock(ctx context.Context, b Block) {
	if at := reflect.ValueOf(b); at.Kind() == reflect.Pointer && !at.IsNil() && formOf(b) != nil {
		bind(ctx, at.Elem())
	}
}

// Bind does so for every StreamField in v, a pointer to a struct.
func Bind(ctx context.Context, v any) { bind(together.NewContent(ctx), reflect.ValueOf(v).Elem()) }

func bind(ctx context.Context, v reflect.Value) {
	for i := range v.NumField() {
		f, field := v.Type().Field(i), reflect.Indirect(v.Field(i))
		if !f.IsExported() && f.Anonymous && v.Field(i).Kind() == reflect.Struct { // a block has the fields of such a struct, too
			bind(ctx, field)
		}
		if !f.IsExported() || !field.IsValid() { // it is a nil pointer
			continue
		}
		if s, ok := field.Addr().Interface().(interface{ In(context.Context) }); ok {
			s.In(ctx)
		}
		if field.Kind() == reflect.Struct && (f.Anonymous || field.Addr().Type().Implements(block)) {
			bind(ctx, field) // the method above may be only that of a page inside
		}
	}
}

// HTML is RenderPublic for templates: {{.Body.HTML}}. It logs the blocks that fail.
func (s Schema[T]) HTML() (out template.HTML) {
	ctx := s.ctx
	if ctx == nil {
		ctx = context.Background()
	}
	list, _ := s.asked.blocks()
	n := max(len(s.stored), len(list))
	if n == 0 || inside.Ends(ctx, n) {
		return ""
	}
	err := context.Cause(ctx)
	if err == nil {
		out, err = s.RenderPublic(ctx)
	}
	if err != nil {
		logs.For(ctx).Error("gotail: streamfield: blocks left out", "error", err)
	}
	return out
}
