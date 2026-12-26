package site

import (
	"context"
	"crypto/sha256"
	"fmt"
	"html/template"
	"reflect"
	"runtime"
	"slices"
	"strings"
	"time"

	"gotail.org/core/streamfield"
)

const blockTemplates = "templates/blocks/"

// RenderBlock renders a block with templates/blocks/TYPE.html, and reports whether it is there.
func (h *Handler) RenderBlock(ctx context.Context, b streamfield.Block) (template.HTML, bool, error) {
	return h.renderPart(blockTemplates+b.Type()+".html", func() (any, error) { return streamfield.Data(ctx, b) })
}

// RenderSnippet does the same with templates/snippets/TABLE.html.
func (h *Handler) RenderSnippet(table string, row any) (template.HTML, bool, error) {
	return h.renderPart("templates/snippets/"+table+".html", func() (any, error) { return row, nil })
}

func (h *Handler) renderPart(path string, data func() (any, error)) (template.HTML, bool, error) {
	h.parts.Store(path, nil)
	if h.modTime(path).IsZero() {
		return "", false, nil
	}
	if runtime.Callers(maxFrames, make([]uintptr, 1)) > 0 {
		return "", true, fmt.Errorf("%s: too much inside each other", path)
	}
	set, err := h.pageTemplate(path)
	if err != nil {
		return "", true, err
	}
	dot, err := data()
	if v := reflect.ValueOf(dot); err != nil || !v.IsValid() || v.Kind() == reflect.Uint && v.IsZero() {
		return "", true, err // nothing is chosen
	}
	body, err := set.render(dot)
	if err != nil {
		return "", true, err // half of it could leave a tag open
	}
	return template.HTML(body), true, nil
}

// maxFrames ends templates that show each other forever. One takes some 30 frames.
const maxFrames = 600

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
	h.parts.Range(func(path, _ any) bool {
		if name := path.(string); !h.modTime(name).IsZero() {
			if set, err := h.pageTemplate(name); err == nil {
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
