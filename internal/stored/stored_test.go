package stored_test

import (
	"reflect"
	"sync"
	"testing"

	"gorm.io/gorm/schema"

	"gotail.org/internal/stored"
)

func TestANumberBecomesAText(t *testing.T) {
	var row struct {
		Size *string
	}
	model, err := schema.Parse(&row, &sync.Map{}, schema.NamingStrategy{})
	if err != nil {
		t.Fatal(err)
	}
	value, err := stored.Of(65)
	if err != nil {
		t.Fatal(err)
	}
	if err := value.SetOn(t.Context(), model.LookUpField("Size"), reflect.ValueOf(&row).Elem()); err != nil || *row.Size != "65" {
		t.Errorf("65 became %q, %v", *row.Size, err)
	}
}
