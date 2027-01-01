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
