package admin

import (
	"reflect"
	"testing"
	"time"

	"github.com/gotailhq/gotail/core/media"
)

type refHolder struct {
	Image    media.ImageRef    `json:"image"`
	Document media.DocumentRef `json:"document"`
	Rating   int               `json:"rating"`
	Weight   float64           `json:"weight"`
	When     time.Time         `json:"when"`
}

// TestSetFieldValueClearsEmptiedFields: an emptied field stores nothing. The
// admin's form submits every field, so without this a page that has no image
// could never be saved, and a cleared number or date kept its old value.
func TestSetFieldValueClearsEmptiedFields(t *testing.T) {
	v := reflect.ValueOf(&refHolder{
		Image:    7,
		Document: 9,
		Rating:   5,
		Weight:   1.5,
		When:     time.Date(2026, 3, 14, 9, 0, 0, 0, time.UTC),
	}).Elem()

	cleared := []struct {
		name string
		fv   reflect.Value
		kind fieldKind
	}{
		{"image", v.Field(0), kindImage},
		{"document", v.Field(1), kindDocument},
		{"number", v.Field(2), kindNumber},
		{"float", v.Field(3), kindFloat},
		{"time", v.Field(4), kindTime},
	}
	for _, c := range cleared {
		if err := setFieldValue(c.fv, c.kind, "", nil, nil); err != nil {
			t.Fatalf("clearing %s: %v", c.name, err)
		}
		if !c.fv.IsZero() {
			t.Errorf("%s = %v after clearing, want the zero value", c.name, c.fv.Interface())
		}
	}

	if err := setFieldValue(v.Field(0), kindImage, "3", nil, nil); err != nil {
		t.Fatalf("setting an image ref: %v", err)
	}
	if got := v.Field(0).Interface().(media.ImageRef); got != 3 {
		t.Errorf("image ref = %d, want 3", got)
	}
	if err := setFieldValue(v.Field(0), kindImage, "not-an-id", nil, nil); err == nil {
		t.Error("a value that is not an id should still be refused")
	}
	if err := setFieldValue(v.Field(2), kindNumber, "", nil, nil); err != nil {
		t.Fatalf("clearing a number: %v", err)
	}
}
