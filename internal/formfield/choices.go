package formfield

import (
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
	for _, c := range Choices(f) {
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
