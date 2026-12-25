package admin_test

import (
	"fmt"
	"net/http"
	"testing"
)

func TestFocalPointOfAnImage(t *testing.T) {
	env := newEnv(t)
	url := fmt.Sprintf("/admin/api/media/%d", uploadFile(t, env, "/admin/api/media/upload", "wide.jpg", makeJPEG(t, 40, 20)))
	// is looks at the form, and at where the lists show the picture.
	is := func(point, position string) {
		t.Helper()
		_, out := doJSON(t, env, "GET", url, env.admin, nil)
		if got, _ := fieldByName(t, out, "focal_point")["value"].(string); got != point {
			t.Errorf("the form has %q, want %q", got, point)
		}
		_, out = doJSON(t, env, "GET", "/admin/api/media", env.admin, nil)
		if got := out["images"].([]any)[0].(map[string]any)["position"]; got != position {
			t.Errorf("in the list it is at %v, want %s", got, position)
		}
	}
	put := func(body map[string]string) (int, map[string]any) {
		w, out := doJSON(t, env, "PUT", url, env.admin, body)
		return w.Code, out
	}
	is("", "50% 50%")
	if code, out := put(map[string]string{"title": "Wide", "alt_text": "", "focal_point": "30,5"}); code != http.StatusOK {
		t.Fatalf("saving a focal point: %d %v", code, out)
	}
	is("30,5", "75% 25%")
	for _, wrong := range []string{"41,5", "30,21", "-1,5", "30,-1", "30", "30,", "30,5,1", "30, 5", "x,y", "30.5,5", "9999999999999999999,1"} {
		code, out := put(map[string]string{"focal_point": wrong})
		if fields, _ := out["fields"].([]any); code != http.StatusBadRequest || len(fields) != 1 || fields[0] != "focal_point" {
			t.Errorf("%q gives %d %v", wrong, code, out)
		}
	}
	if code, out := put(map[string]string{"alt_text": "A wide one"}); code != http.StatusOK { // as the list does
		t.Fatalf("saving the alt text: %d %v", code, out)
	}
	is("30,5", "75% 25%")
	for _, edge := range []string{"0,0", "40,20"} {
		if code, out := put(map[string]string{"focal_point": edge}); code != http.StatusOK {
			t.Errorf("%q gives %d %v", edge, code, out)
		}
	}
	is("40,20", "100% 100%")
	if code, out := put(map[string]string{"focal_point": ""}); code != http.StatusOK {
		t.Fatalf("taking it away: %d %v", code, out)
	}
	is("", "50% 50%")
}
