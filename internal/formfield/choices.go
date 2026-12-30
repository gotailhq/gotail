package formfield

import (
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"strconv"
)

// Choice is one of the values that a field can have, when its type has a list of them.
type Choice struct {
	Value string // as a form sends it
	Label string // what String() of the type says, or else the value
}

// Choices are the values that the type of f allows, or none when it allows any:
//
//	type Section string
//
//	func (Section) Choices() []Section { return []Section{News, Sport} }
func Choices(f reflect.StructField) (choices []Choice) { return ChoicesOf(Base(f.Type)) }

func ChoicesOf(t reflect.Type) (choices []Choice) {
	if !hasChoices(t) {
		return nil
	}
	list := reflect.Zero(t).MethodByName("Choices").Call(nil)[0]
	for i := range list.Len() {
		v := list.Index(i)
		choices = append(choices, Choice{ChoiceValue(v), fmt.Sprint(v.Interface())})
	}
	return choices
}

// IsList reports whether a field of type t has several values of a type with Choices: []Section.
func IsList(t reflect.Type) bool { return t.Kind() == reflect.Slice && hasChoices(t.Elem()) }

// ListText is such a list as a form has it: ["News","Sport"], and a number is a text there too.
func ListText(list reflect.Value) string {
	values := make([]string, list.Len())
	for i := range values {
		values[i] = ChoiceValue(list.Index(i))
	}
	text, _ := json.Marshal(values)
	return string(text)
}

// SetList sets list to what a form has sent.
func SetList(list reflect.Value, text string) error {
	var values []string
	if text != "" {
		if err := json.Unmarshal([]byte(text), &values); err != nil {
			return errors.New("must be a list")
		}
	}
	all := reflect.Zero(list.Type())
	for _, value := range values {
		one := reflect.New(list.Type().Elem()).Elem()
		if one.Kind() == reflect.String {
			one.SetString(value)
		} else if err := json.Unmarshal([]byte(value), one.Addr().Interface()); err != nil {
			return fmt.Errorf("cannot be “%s”", value)
		}
		all = reflect.Append(all, one)
	}
	list.Set(all)
	return nil
}

// checkList panics when GORM would refuse a list of choices. In a page type GoTail gives it a column, see core/page/lists.go.
func checkList(t reflect.Type, f reflect.StructField) {
	if !IsList(f.Type) || option(f, "JSON") != "" || option(f, "SERIALIZER") != "" {
		return
	}
	if base, ok := t.FieldByName("BasePage"); ok && base.Type.String() == "page.BasePage" {
		if base.Index[0] > f.Index[0] {
			panic(fmt.Sprintf("gotail: %s: put page.BasePage above the field %s: GORM reads them in that order, and BasePage tells it how to store a list", t, f.Name))
		}
		return
	}
	panic(fmt.Sprintf("gotail: %s: the field %s needs the tag gorm:\"json\", or GORM has no column for a list", t, f.Name))
}

func hasChoices(t reflect.Type) bool {
	m, ok := t.MethodByName("Choices")
	return ok && m.Type.NumIn() == 1 && m.Type.NumOut() == 1 && m.Type.Out(0) == reflect.SliceOf(t) && (t.Kind() == reflect.String || isNumber(t.Kind()))
}

// ChoiceValue is v as a text, and not what its String method says.
func ChoiceValue(v reflect.Value) string {
	switch {
	case v.Kind() == reflect.String:
		return v.String()
	case v.CanInt():
		return strconv.FormatInt(v.Int(), 10)
	case v.CanUint():
		return strconv.FormatUint(v.Uint(), 10)
	}
	return strconv.FormatFloat(v.Float(), 'f', -1, v.Type().Bits())
}

// checkChoices panics when no editor could choose something of f, or could not tell two of them apart.
func checkChoices(t reflect.Type, f reflect.StructField) {
	of := Base(f.Type)
	if of.Kind() == reflect.Slice {
		of = of.Elem()
	}
	m, ok := of.MethodByName("Choices")
	if !ok {
		if _, ok := reflect.PointerTo(of).MethodByName("Choices"); ok && of.Kind() != reflect.Struct {
			panic(fmt.Sprintf("gotail: %s: the type of %s has Choices only as a pointer: write func (%s) Choices()", t, f.Name, of.Name()))
		}
		return
	}
	if !hasChoices(of) {
		panic(fmt.Sprintf("gotail: %s: the type of %s has to have the method Choices() []%s, and be a text or a number, but has %s", t, f.Name, of.Name(), m.Type))
	}
	values, labels := map[string]bool{}, map[string]bool{}
	for _, c := range ChoicesOf(of) {
		if c.Value == "" {
			panic(fmt.Sprintf("gotail: %s: one of the choices of %s is empty: make the field a *%s, and it may stay empty", t, f.Name, of.Name()))
		}
		if values[c.Value] || labels[c.Label] {
			panic(fmt.Sprintf("gotail: %s: %s has the choice %q twice", t, f.Name, c.Label))
		}
		values[c.Value], labels[c.Label] = true, true
	}
	if len(values) == 0 {
		panic(fmt.Sprintf("gotail: %s: %s has no choices", t, f.Name))
	}
}
