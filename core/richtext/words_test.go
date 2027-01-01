package richtext_test

import (
	"context"
	"testing"

	"gotail.org/core/richtext"
	"gotail.org/core/streamfield"
)

// The search reads thousands of texts, so it does not make their HTML for that. It has to find the same words.
func TestWordsAreThoseThatVisitorsSee(t *testing.T) {
	ctx := streamfield.WithResolvers(context.Background(), streamfield.Resolvers{})
	for _, text := range []string{
		"", "plain", "two\n\nparts & more", "a < b and c > d", "AT&T &amp; co &copy;", "<p>One</p><p>Two</p>", "<p>O<strong>n</strong>e</p>", `<a href="page:7">Link</a>s`,
		`<img src="image:5" alt="A boat">x`, "<script>alert(1)</script>After", "<style>p{}</style>After", "<iframe>inner</iframe>After", "<noscript>none</noscript>After",
		"<object>thing</object>After", "<title>T</title>After", "<!-- note -->After", "<span>in</span>side", "<p>1 &lt; 2</p>", "<td>a</td><td>b</td>", "<p>unclosed", "a<br>b",
		"<mark>m</mark>n", "<small>s</small>n", "<del>d</del>n", "<p>a<wbr>b</p>", "<p>a<!-- note -->b</p>", "<font>f</font>n", "<abbr>f</abbr>n",
	} {
		shown, err := richtext.HTML(ctx, text)
		if err != nil {
			t.Fatal(err)
		}
		if want, got := streamfield.MarkupWords(string(shown)), richtext.Words(text); got != want {
			t.Errorf("%q has the words %q, and visitors see %q", text, got, want)
		}
	}
}
