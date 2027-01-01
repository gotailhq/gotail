package tidy_test

import (
	"strings"
	"testing"

	"gotail.org/internal/tidy"
)

func TestText(t *testing.T) {
	for _, s := range []string{"", " ", "a", " a", "a ", "a b", "a  b", "a\nb", "\ta\u00a0b\u2003\r\n c ", "é ü  日本", "a\xff  \xfeb", "\x85"} {
		if want, got := strings.Join(strings.Fields(s), " "), tidy.Text(s); got != want {
			t.Errorf("%q becomes %q, want %q", s, got, want)
		}
	}
	tidied := "one two three"
	if n := testing.AllocsPerRun(10, func() { tidy.Text(tidied) }); n != 0 {
		t.Errorf("a tidy text takes memory %v times", n)
	}
}

func TestBuilder(t *testing.T) {
	for _, pieces := range [][]string{{"O", "n", "e"}, {"One ", "two"}, {"One", " two"}, {" ", "One", "\n"}, {"a  b", "c d e", " f\u00a0g ", "é ü"}, {"a b ", " c"}, {"", " ", ""}, {"日本 ", "語"}, {"a \xff b"}} {
		var b, same tidy.Builder
		for _, piece := range pieces {
			b.WriteString(piece)
			same.WriteBytes([]byte(piece))
		}
		if want := strings.Join(strings.Fields(strings.Join(pieces, "")), " "); b.String() != want || same.String() != want {
			t.Errorf("%q become %q and %q, want %q", pieces, b.String(), same.String(), want)
		}
	}
	var b tidy.Builder
	b.Space()
	b.WriteString("One")
	b.Space()
	b.Space()
	b.WriteString("two")
	b.Space()
	if b.String() != "One two" {
		t.Errorf("%q", b.String())
	}
}

// Whatever a text has in it, the result is that of the standard library.
func FuzzText(f *testing.F) {
	for _, s := range []string{"a b", " a\t\u2003b\xff ", "\x85\u0085 x"} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, s string) {
		want := strings.Join(strings.Fields(s), " ")
		var b tidy.Builder
		b.WriteString(s)
		if tidy.Text(s) != want || b.String() != want {
			t.Errorf("%q becomes %q and %q, want %q", s, tidy.Text(s), b.String(), want)
		}
	})
}
