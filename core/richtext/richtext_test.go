package richtext

import (
	"context"
	"errors"
	"html/template"
	"strings"
	"testing"

	"gotail.org/core/streamfield"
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

// A project starts with a text field and makes it a rich text later.
func TestAPlainTextKeepsItsParagraphs(t *testing.T) {
	for stored, want := range map[string]template.HTML{
		"One line": "<p>One line</p>",
		"One.\r\nStill one.\r\n\r\nTwo & 1 < 3.\n\n\nWrite to <ada@harbour.example>": "<p>One.<br>Still one.</p><p>Two &amp; 1 &lt; 3.</p>" +
			"<p>Write to &lt;ada@harbour.example&gt;</p>",
		"One <b>bold</b>\n\nword":                            "One <b>bold</b>\n\nword",
		"One\n\u00a0\nharbour.example/?day=2&region=3&amp;x": "<p>One</p><p>harbour.example/?day=2&amp;region=3&amp;x</p>",
		" \n": "",
	} {
		if got := RichText(stored).HTML(); got != want {
			t.Errorf("%q became %s", stored, got)
		}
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
		`<ol start="3" type="a"><li>c</li></ol>`,
	} {
		if out := Sanitize(in); out != in {
			t.Errorf("%s became %s", in, out)
		}
	}
	if out := Sanitize(`<img src="data:image/svg+xml;base64,PHN2Zz4=">`); strings.Contains(out, "data:") {
		t.Errorf("a data URL survived: %s", out)
	}
}

func library() context.Context {
	gone := errors.New("not online")
	return streamfield.WithResolvers(context.Background(), streamfield.Resolvers{
		Page: func(_ context.Context, id uint) (string, string, error) {
			if id != 7 {
				return "", "", gone
			}
			return "/about & co", "About", nil
		},
		Document: func(_ context.Context, id uint) (string, string, error) {
			if id != 3 {
				return "", "", gone
			}
			return "/media/times.pdf", "Times", nil
		},
		Media: func(_ context.Context, id uint, _ string) (streamfield.Rendition, error) {
			if id != 5 {
				return streamfield.Rendition{}, gone
			}
			return streamfield.Rendition{URL: "https://cdn.example/crane.jpg", Alt: `A "red" crane`, Width: 80, Height: 60}, nil
		},
	})
}

func TestReferencesBecomeAddresses(t *testing.T) {
	for stored, want := range map[string]string{
		`<p>See <a href="page:7">us</a>.</p>`:                      `<p>See <a href="/about &amp; co">us</a>.</p>`,
		`<a href="page:7#team" title="Who">us</a>`:                 `<a href="/about &amp; co#team" title="Who">us</a>`,
		`<a href="document:3">Times</a>`:                           `<a href="/media/times.pdf">Times</a>`,
		`<img src="image:5">`:                                      `<img src="https://cdn.example/crane.jpg" alt="A &#34;red&#34; crane" width="80" height="60">`,
		`<img src="image:5" alt="">`:                               `<img src="https://cdn.example/crane.jpg" alt="" width="80" height="60">`,
		`<img src="image:5" alt="" width="40">`:                    `<img src="https://cdn.example/crane.jpg" alt="" width="40">`,
		`<a href="image:5"><img src="image:5" alt="x"></a>`:        `<a href="https://cdn.example/crane.jpg"><img src="https://cdn.example/crane.jpg" alt="x" width="80" height="60"></a>`,
		`<p>a <a href="page:8">b <em>c</em></a> d</p>`:             `<p>a b <em>c</em> d</p>`,
		`a<img src="image:9">b`:                                    `ab`,
		`<a href="page:8">x</a><a href="/y">y</a>`:                 `x<a href="/y">y</a>`,
		`<a href="page:7" onclick="x()">us</a><script>x</script>`:  `<a href="/about &amp; co">us</a>`,
		`<a href="page:x">x</a> page:7 <a href="/page:7">y</a>`:    `<a href="page:x">x</a> page:7 <a href="/page:7">y</a>`,
		`<a href="page:99999999999999999999999">x</a>`:             `<a href="page:99999999999999999999999">x</a>`,
		`<table><tr><td colspan="2" style="x">a</td></tr></table>`: `<table><tr><td colspan="2">a</td></tr></table>`,
	} {
		if got, err := HTML(library(), stored); err != nil || string(got) != want {
			t.Errorf("%s\nis %s\nwant %s (%v)", stored, got, want, err)
		}
	}
}

func TestAnIDThatIsTooLargeIsNoOtherID(t *testing.T) {
	// 7 and 5 for a system of 32 bits that cuts them off
	const stored = `<a href="page:4294967303">x</a><img src="image:4294967301">`
	if got, err := HTML(library(), stored); err != nil || got != "x" {
		t.Errorf("%s\nis %s (%v)", stored, got, err)
	}
	References(stored, func(kind string, id uint) {
		if id == 7 || id == 5 {
			t.Errorf("%s has %s %d in it", stored, kind, id)
		}
	})
}

func TestWords(t *testing.T) {
	for stored, want := range map[string]string{
		`<p>One</p><p>b<b>ol</b>d&nbsp;&amp; <a href="page:7">here</a></p>`: "One bold & here",
		`<ul><li>a</li><li>b</li></ul>c<br>d<script>x()</script>`:           "a b c d",
		``: "",
	} {
		if got := RichText(stored).Text(); got != want {
			t.Errorf("the words of %s are %q, want %q", stored, got, want)
		}
	}
}

type shouting struct{ TiptapBackend }

func (shouting) HTML(_ context.Context, stored string) (template.HTML, error) {
	if stored == "bad" {
		return "", errors.New("bad")
	}
	return template.HTML("<p>" + strings.ToUpper(stored) + "</p>"), nil
}

func TestAProjectsOwnBackend(t *testing.T) {
	UseDefaultBackend(shouting{})
	t.Cleanup(func() { UseDefaultBackend(nil) })
	if got := RichText("hello").HTML(); got != "<p>HELLO</p>" {
		t.Errorf("shown as %s", got)
	}
	if got := RichText("hello").Text(); got != "HELLO" {
		t.Errorf("found as %s", got)
	}
	if got := RichText("bad").HTML(); got != "" {
		t.Errorf("a text that cannot be shown is %s", got)
	}
}
