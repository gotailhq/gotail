package samejson_test

import (
	"testing"

	"github.com/gotailhq/gotail/internal/samejson"
)

func TestCanonical(t *testing.T) {
	for in, want := range map[string]string{
		`{"b": 1.50, "a": [3, {"d":null,"c":"x"}]}`: `{"a":[3,{"c":"x","d":null}],"b":1.50}`,
		`"a\u0000b \\u0000"`:                        `"ab \\u0000"`,
		`"half \ud83d"`:                             `"half ` + "\ufffd" + `"`,
		`12345678901234567890`:                      `12345678901234567890`,
	} {
		if got, err := samejson.Canonical([]byte(in)); err != nil || string(got) != want {
			t.Errorf("%s became %s, %v; want %s", in, got, err, want)
		}
	}
	if _, err := samejson.Canonical([]byte(`{"a":`)); err == nil {
		t.Error("broken JSON is accepted")
	}
}
