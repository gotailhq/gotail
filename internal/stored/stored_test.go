package stored_test

import (
	"reflect"
	"sync"
	"testing"
	"time"

	"gorm.io/gorm/schema"

	"gotail.org/internal/stored"
)

// A draft has kept a value, and its field has another type now.
func TestAValueFitsItsField(t *testing.T) {
	type fields struct {
		Text   *string
		Number *int
		Price  float64
		Sold   *bool
		Body   *string `gorm:"type:jsonb"`
	}
	model, err := schema.Parse(&fields{}, &sync.Map{}, schema.NamingStrategy{})
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		value  any
		isJSON bool
		field  string
		want   any // or nil if it does not fit
	}{
		{65, false, "Text", "65"}, {"65", false, "Number", 65}, {"65.5", false, "Price", 65.5}, {true, false, "Number", 1}, {"true", false, "Sold", true},
		{"Saturday", false, "Number", nil},
		{19.75, false, "Text", "19.75"}, {1e6, false, "Text", "1000000"}, {true, false, "Text", "true"},
		{time.Date(2026, 3, 14, 0, 0, 0, 0, time.UTC), false, "Text", "2026-03-14"}, {time.Date(2026, 3, 14, 19, 30, 0, 0, time.UTC), false, "Text", "2026-03-14 19:30:00+00:00"},
		{19.75, false, "Number", nil}, {"19.75", false, "Number", nil}, {3.0, false, "Number", 3}, {"3.00", false, "Number", 3}, {"0.00", false, "Number", 0}, {"3", false, "Price", 3.0},
		{`"To be"`, false, "Body", `"\"To be\""`}, {"2026", false, "Body", `"2026"`}, {`{"items":[]}`, false, "Body", `{"items":[]}`},
		{`"Fog"`, true, "Body", `"Fog"`}, {`"Fog"`, true, "Text", "Fog"}, {`{"items":[]}`, true, "Text", `{"items":[]}`},
	} {
		of := stored.Of
		if tc.isJSON {
			of = stored.OfJSON
		}
		value, err := of(tc.value)
		if err != nil {
			t.Fatal(err)
		}
		var row fields
		err = value.SetOn(t.Context(), model.LookUpField(tc.field), reflect.ValueOf(&row).Elem())
		if tc.want == nil {
			if err == nil {
				t.Errorf("%v fits %s", tc.value, tc.field)
			}
			continue
		}
		got := reflect.Indirect(reflect.ValueOf(row).FieldByName(tc.field))
		if err != nil || !got.IsValid() || got.Interface() != tc.want {
			t.Errorf("%v became %v in %s, %v, want %v", tc.value, got, tc.field, err, tc.want)
		}
	}
}
