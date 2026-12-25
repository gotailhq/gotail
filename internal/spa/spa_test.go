package spa

import (
	"strings"
	"testing"
)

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
