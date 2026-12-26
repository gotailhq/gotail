package spa

import (
	"bytes"
	"compress/gzip"
	"io/fs"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/fstest"
)

// A release has the large files packed.
func TestAPackedFile(t *testing.T) {
	const script = "alert('packed')"
	var packed bytes.Buffer
	gz := gzip.NewWriter(&packed)
	_, _ = gz.Write([]byte(script))
	_ = gz.Close()
	defer func(real fs.ReadFileFS) { dist = real }(dist)
	dist = fstest.MapFS{"dist/assets/packed.js.gz": {Data: packed.Bytes()}, "dist/packed.md.gz": {Data: packed.Bytes()}}
	for _, tc := range []struct{ path, accepts, encoding, body, mime string }{
		{"/admin/assets/packed.js", "br, gzip", "gzip", packed.String(), "text/javascript; charset=utf-8"},
		{"/admin/assets/packed.js", "", "", script, "text/javascript; charset=utf-8"},
		{"/admin/packed.md", "gzip", "gzip", packed.String(), "text/plain; charset=utf-8"},
	} {
		w, r := httptest.NewRecorder(), httptest.NewRequest("GET", tc.path, nil)
		r.Header.Set("Accept-Encoding", tc.accepts)
		New(Brand{}, false).ServeHTTP(w, r)
		if h := w.Header(); w.Body.String() != tc.body || h.Get("Content-Encoding") != tc.encoding || h.Get("Content-Type") != tc.mime || h.Get("ETag") == "" {
			t.Errorf("%s for %q: %q with %v", tc.path, tc.accepts, w.Body, h)
		}
	}
}

func TestScriptsGoBeforeTheBundleAndStylesAfterIt(t *testing.T) {
	a := New(Brand{}, false)
	a.AddStyle("pink.css", []byte(":root { --accent: pink }"))
	got := string(a.inject([]byte(`<head><script>1</script><link rel="modulepreload" href="/admin/assets/index.js">` +
		`<script type="module" src="/admin/assets/index.js"></script><link rel="stylesheet" href="/admin/assets/index.css"></head><body></body>`)))
	last := 0
	for _, tag := range []string{"<script>1<", `rel="modulepreload"`, `src="/admin/ext/`, `src="/admin/assets/index.js"`, `href="/admin/assets/index.css"`, `href="/admin/ext/pink.css`, "</head>"} {
		at := strings.Index(got, tag)
		if at < last {
			t.Errorf("%s is at %d, and what goes before it at %d:\n%s", tag, at, last, got)
		}
		last = at
	}
}
