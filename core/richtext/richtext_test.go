package richtext

import (
	"html/template"
	"strings"
	"testing"
)

func TestSanitizeStripsScriptsAndUnsafeSchemes(t *testing.T) {
	in := `<p onclick="x()">Hi</p><script>alert(1)</script>` +
		`<a href="javascript:bad()">x</a><a href="https://example.com">ok</a><b>bold</b>`
	out := Sanitize(in)
	for _, bad := range []string{"script", "onclick", "javascript:"} {
		if strings.Contains(out, bad) {
			t.Errorf("unsafe content survived sanitization: %s", out)
		}
	}
	for _, want := range []string{`<a href="https://example.com">ok</a>`, "<b>bold</b>", "<p>Hi</p>"} {
		if !strings.Contains(out, want) {
			t.Errorf("allowed content dropped: %s", out)
		}
	}
}

func TestHTMLReturnsSanitizedTemplateHTML(t *testing.T) {
	r := RichText("<p>hi</p><script>x</script>")
	if got := r.HTML(); got != template.HTML("<p>hi</p>") {
		t.Errorf("unexpected render: %v", got)
	}
}

func TestSanitizeKeepsWhatTheEditorMakes(t *testing.T) {
	for _, in := range []string{
		`<a href="/about/">x</a>`,
		`<a href="#team">x</a>`,
		`<a href="mailto:a@example.com">x</a>`,
		`<a href="tel:+123">x</a>`,
		`<img src="/media/cat.jpg" alt="Cat">`,
		`one<div>two</div>`,
		`one<hr>two`,
	} {
		if out := Sanitize(in); out != in {
			t.Errorf("%s became %s", in, out)
		}
	}
	if out := Sanitize(`<img src="data:image/svg+xml;base64,PHN2Zz4=">`); strings.Contains(out, "data:") {
		t.Errorf("a data URL survived: %s", out)
	}
}
