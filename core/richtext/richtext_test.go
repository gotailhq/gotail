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
