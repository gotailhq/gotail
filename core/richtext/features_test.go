package richtext

import "testing"

func TestLimit(t *testing.T) {
	for _, tc := range []struct {
		allowed      Features
		stored, want string
	}{
		{Features{Without: []string{"table"}}, `<p>One &amp; <b>two</b><br/></p>`, `<p>One &amp; <b>two</b><br/></p>`},
		{Features{Without: []string{"table"}}, `<p>a</p><table><thead><tr><th>Day</th><th>Hours</th></tr></thead><tbody><tr><td><p>Mon</p><p>Tue</p></td><td></td></tr></tbody></table><p>b</p>`,
			`<p>a</p><p>Day</p><p>Hours</p><p>Mon</p><p>Tue</p><p>b</p>`},
		{Features{Without: []string{"h3", "h4"}}, `<h1>1</h1><h2>2</h2><h3>3</h3><h4>4</h4>`, `<h1>1</h1><h2>2</h2><h2>3</h2><h2>4</h2>`},
		{Features{Without: []string{"h2", "h3"}}, `<h2>2</h2><h3>3</h3><h4>4</h4>`, `<h4>2</h4><h4>3</h4><h4>4</h4>`},
		{Features{Without: []string{"h2", "h3", "h4", "code-block"}}, `<h2 id="x">2 <em>x</em></h2><pre><code>a</code></pre>`, `<p>2 <em>x</em></p><p><code>a</code></p>`},
		{Features{Without: []string{"code"}}, `<p>a <code>b</code></p><pre><code>c</code></pre>`, `<p>a b</p><pre><code>c</code></pre>`},
		{Features{Without: []string{"image", "hr"}}, `<p><img src="image:5"></p><p>a <img src="image:5">b</p><hr>`, `<p>a b</p>`},
		{Features{Without: []string{"ul"}}, `<ul><li>a</li><li>b</li></ul>`, `<ol><li>a</li><li>b</li></ol>`},
		{Features{Without: []string{"ul", "ol"}}, `<ul> <li>a <b>x</b><ul><li>b</li></ul></li> <li><p>c</p></li></ul>`, `<p>a <b>x</b></p><p>b</p><p>c</p>`},
		{Features{Without: []string{"blockquote", "link"}}, `<blockquote><p>a <a href="page:7">b</a></p></blockquote><blockquote>c</blockquote>`, `<p>a b</p><p>c</p>`},
		{Features{Only: []string{}}, `<h2>a</h2><p><strong>b</strong> <i>c</i> <u>d</u> <s>e</s> <sub>f</sub> <sup>g</sup></p>`, `<p>a</p><p>b c d e f g</p>`},
	} {
		if got := Limit(tc.stored, tc.allowed); got != tc.want {
			t.Errorf("%s\nbecame %s\nwant   %s", tc.stored, got, tc.want)
		}
	}
	for _, tc := range []struct {
		allowed Features
		name    string
		want    bool
	}{
		{Features{}, "table", true}, {Features{}, "sign", true},
		{Features{Only: []string{"bold", "sign"}}, "sign", true}, {Features{Only: []string{"bold"}}, "sign", false}, {Features{Only: []string{}}, "bold", false},
		{Features{Without: []string{"table", "sign"}}, "sign", false}, {Features{Without: []string{"table"}}, "sign", true}, {Features{Without: []string{"table"}}, "table", false},
	} {
		if got := tc.allowed.Allows(tc.name); got != tc.want {
			t.Errorf("%+v allows %s: %v", tc.allowed, tc.name, got)
		}
	}
}
