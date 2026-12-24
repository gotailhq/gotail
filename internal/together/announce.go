package together

import "context"

type announced struct{}

// Announce tells which records some content is going to show, by kind. With the context that it
// returns, the parts of the content do not announce theirs again.
func Announce(ctx context.Context, tell func(kind string, ids []uint), references func(add func(kind string, id uint))) context.Context {
	if tell == nil || ctx.Value(announced{}) == true {
		return ctx
	}
	found := map[string][]uint{}
	references(func(kind string, id uint) {
		if id != 0 {
			found[kind] = append(found[kind], id)
		}
	})
	for kind, ids := range found {
		tell(kind, ids)
	}
	return context.WithValue(ctx, announced{}, true)
}

// NewContent returns ctx for another content, such as a page that a block shows.
func NewContent(ctx context.Context) context.Context {
	if ctx.Value(announced{}) == true {
		ctx = context.WithValue(ctx, announced{}, false)
	}
	return ctx
}
