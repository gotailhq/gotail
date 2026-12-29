package terminal

import (
	"cmp"
	"context"
	"fmt"
	"log/slog"
	"net/http"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode"

	"gotail.org/internal/httpstatus"
)

// Requests prints a line for every request to next, without the query string. What Log hears of a request while it runs stands
// below its line.
func (o Out) Requests(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start, heard := time.Now(), &heard{}
		rec := &httpstatus.Recorder{ResponseWriter: w}
		r = r.WithContext(context.WithValue(r.Context(), heard0, heard))
		defer func() { // the files of a large form: the server only knows of those in its own request
			if r.MultipartForm != nil {
				_ = r.MultipartForm.RemoveAll()
			}
		}()
		next.ServeHTTP(rec, r)
		path := r.URL.Path
		if strings.ContainsFunc(path, func(c rune) bool { return !unicode.IsPrint(c) }) {
			path = r.URL.EscapedPath()
		}
		colour := Green
		switch status := rec.Status(); {
		case status >= 500:
			colour = Red
		case status >= 400:
			colour = Yellow
		case status >= 300:
			colour = Cyan
		}
		line := fmt.Sprintf("%s  %s  %-4s  %-28s  %s\n", o.In(Grey, start.Format(time.TimeOnly)), o.In(colour, fmt.Sprint(rec.Status())), r.Method, path,
			o.In(Grey, fmt.Sprintf("%6s", fmt.Sprintf("%d ms", time.Since(start).Milliseconds()))))
		for _, text := range heard.all() {
			line += strings.Repeat(" ", 15) + text + "\n"
		}
		o.Print(line)
	})
}

type heardKey struct{}

var heard0 heardKey

// heard is what the log says about one request.
type heard struct {
	mu    sync.Mutex
	texts []string
}

func (h *heard) add(text string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.texts = append(h.texts, text)
}

func (h *heard) all() []string {
	h.mu.Lock()
	defer h.mu.Unlock()
	return slices.Clone(h.texts)
}

// Log is a log for people, for a program that has no other.
func (o Out) Log() slog.Handler { return &log{out: o} }

type log struct {
	out   Out
	attrs []slog.Attr
}

func (l *log) Enabled(_ context.Context, level slog.Level) bool { return level >= slog.LevelInfo }

func (l *log) WithAttrs(attrs []slog.Attr) slog.Handler {
	return &log{l.out, slices.Concat(l.attrs, attrs)}
}

func (l *log) WithGroup(string) slog.Handler { return l }

func (l *log) Handle(ctx context.Context, r slog.Record) error {
	text, more := strings.TrimPrefix(strings.TrimPrefix(r.Message, "gotail: "), "gotail "), ""
	attrs := slices.Clone(l.attrs)
	r.Attrs(func(a slog.Attr) bool { attrs = append(attrs, a); return true })
	request, _ := ctx.Value(heard0).(*heard)
	for _, a := range attrs {
		switch {
		case a.Key == "error":
			text += ": " + a.Value.String()
		case request == nil || a.Key != "path" && a.Key != "method": // or they stand in the line of the request
			more += " " + a.String()
		}
	}
	colour, level := Grey, "info"
	switch {
	case r.Level >= slog.LevelError:
		colour, level = Red, "error"
	case r.Level >= slog.LevelWarn:
		colour, level = Yellow, "warning"
	}
	if request != nil {
		text = strings.TrimPrefix(text, "site: server error: ") // the line above it says so
		request.add(l.out.In(colour, text) + l.out.In(Grey, more))
		return nil
	}
	l.out.Print(fmt.Sprintf("%s  %s  %s%s\n", l.out.In(Grey, cmp.Or(r.Time, time.Now()).Format(time.TimeOnly)), l.out.In(colour, level), text, l.out.In(Grey, more)))
	return nil
}
