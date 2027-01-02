package site

import (
	"context"
	"crypto/sha256"
	"fmt"
	"html/template"
	"reflect"
	"slices"
	"strings"
	"time"

	"gotail.org/core/streamfield"
	"gotail.org/internal/inside"
)

// RenderBlock renders a block with its template, and reports whether that is there.
func (h *Handler) RenderBlock(ctx context.Context, b streamfield.Block) (template.HTML, bool, error) {
	return h.renderPart(ctx, templateFile{streamfield.TemplateOf(b), true}, func() (any, error) { return streamfield.Data(ctx, b) })
}

// RenderSnippet does the same with a snippet.
func (h *Handler) RenderSnippet(ctx context.Context, row any) (template.HTML, bool, error) {
	return h.renderPart(ctx, templateFile{pathOf(row), false}, func() (any, error) { return row, nil })
}

// pathOf is the template that a page or a snippet names.
func pathOf(row any) string {
	if named, ok := row.(interface{ TemplatePath() string }); ok {
		return strings.TrimSpace(named.TemplatePath())
	}
	return ""
}

// warnOfBlocks names the blocks that visitors would not see. Whether a template is there can depend on what is in the block.
func (h *Handler) warnOfBlocks() {
	for _, b := range streamfield.RegisteredBlocks() {
		_, hasTemplate := b.(streamfield.WithTemplate)
		_, hasHTML := b.(streamfield.WithHTML)
		if !hasTemplate && !hasHTML {
			h.Logger.Warn("gotail: a block is not on the site, because it has neither a method TemplatePath nor RenderPublic", "block", b.Type())
		}
	}
}

func (h *Handler) renderPart(ctx context.Context, file templateFile, data func() (any, error)) (template.HTML, bool, error) {
	if file.path == "" {
		return "", false, nil
	}
	h.parts.Store(file, nil)
	if h.modTime(file.path).IsZero() {
		return "", false, nil
	}
	if inside.TooDeep() {
		return "", true, fmt.Errorf("%s: %w", file.path, inside.ErrEndless)
	}
	set, err := h.template(file)
	if err != nil {
		return "", true, err
	}
	dot, err := data()
	if v := reflect.ValueOf(dot); err != nil || !v.IsValid() || v.Kind() == reflect.Uint && v.IsZero() {
		return "", true, err // nothing is chosen
	}
	body, err := inside.Template(func() ([]byte, error) { return set.render(ctx, dot) })
	if err != nil {
		return "", true, err // half of it could leave a tag open
	}
	return template.HTML(body), true, nil
}

type partsState struct {
	at    time.Time
	stamp string
}

var maxPartsAge = time.Second

// partsStamp changes with every template that a block or snippet used, or did not find.
func (h *Handler) partsStamp() string {
	if last := h.partsAt.Load(); last != nil && time.Since(last.at) < maxPartsAge {
		return last.stamp
	}
	var stamps []string
	h.parts.Range(func(key, _ any) bool {
		if file := key.(templateFile); !h.modTime(file.path).IsZero() {
			name := file.path
			if set, err := h.template(file); err == nil {
				name += set.stamp
			}
			stamps = append(stamps, name)
		}
		return true
	})
	slices.Sort(stamps)
	sum := sha256.Sum256([]byte(strings.Join(stamps, " ")))
	now := &partsState{at: time.Now(), stamp: fmt.Sprintf("%x", sum[:8])}
	h.partsAt.Store(now)
	return now.stamp
}
