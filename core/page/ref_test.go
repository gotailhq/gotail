package page_test

import (
	"fmt"
	"strings"
	"testing"

	"gotail.org/core/page"
)

type (
	goodChoice  string
	otherSlice  string
	needsText   struct{ A int }
	noChoices   string
	twice       string
	withEmpty   string
	byPointer   string
	halfPointer int
	noPages     struct{}
	plainStruct struct{}
)

func (goodChoice) Choices() []goodChoice   { return []goodChoice{"A", "B"} }
func (otherSlice) Choices() []string       { return []string{"A"} }
func (needsText) Choices() []needsText     { return []needsText{{1}} }
func (noChoices) Choices() []noChoices     { return nil }
func (twice) Choices() []twice             { return []twice{"A", "A"} }
func (withEmpty) Choices() []withEmpty     { return []withEmpty{"", "A"} }
func (*byPointer) Choices() []byPointer    { return []byPointer{"A"} }
func (halfPointer) Choices() []halfPointer { return []halfPointer{1} }
func (*halfPointer) String() string        { return "One" }
func (noPages) Pages() []page.PageInterface {
	return nil
}

type fieldPage[T any] struct {
	page.BasePage
	Field *T `json:"field"`
}

func (fieldPage[T]) ContentType() string  { return "tests.FieldPage" }
func (fieldPage[T]) TemplatePath() string { return "" }

func registering(p page.PageInterface) (said string) {
	page.ResetPageTypes()
	defer func() {
		if v := recover(); v != nil {
			said = fmt.Sprint(v)
		}
	}()
	page.RegisterPageType(p)
	return "fine"
}

func TestAFieldThatNobodyCouldUseEndsTheStart(t *testing.T) {
	defer page.ResetPageTypes()
	for want, p := range map[string]page.PageInterface{
		"fine":                                &fieldPage[goodChoice]{},
		"has to have the method Choices() []": &fieldPage[otherSlice]{},
		"has no choices":                      &fieldPage[noChoices]{},
		`has the choice "A" twice`:            &fieldPage[twice]{},
		"one of the choices of Field is empty: make the field a *withEmpty": &fieldPage[withEmpty]{},
		"has Choices only as a pointer":                                     &fieldPage[byPointer]{},
		"has String only as a pointer: write func (halfPointer) String()":   &fieldPage[halfPointer]{},
		"returns no page types: use page.Ref[page.Any]":                     &fieldPage[page.Ref[noPages]]{},
		"this is no page type":                                              &fieldPage[page.Ref[plainStruct]]{},
	} {
		if got := registering(p); !strings.Contains(got, want) {
			t.Errorf("%T: %s\nwant %s", p, got, want)
		}
	}
	for _, p := range []page.PageInterface{&fieldPage[page.Ref[page.Any]]{}, &fieldPage[page.Ref[SectionPage]]{}} {
		if got := registering(p); got != "fine" {
			t.Errorf("%T: %s", p, got)
		}
	}
	_ = needsText{}.Choices // a struct is a list of blocks, or not in the form at all
}
