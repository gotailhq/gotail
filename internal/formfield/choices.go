package formfield

import (
	"bytes"
	"database/sql/driver"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"slices"
	"strconv"
	"strings"

	"gorm.io/gorm/schema"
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
	if !HasChoices(t) {
		return nil
	}
	list := reflect.Zero(t).MethodByName("Choices").Call(nil)[0]
	for i := range list.Len() {
		v := list.Index(i)
		choices = append(choices, Choice{ChoiceValue(v), fmt.Sprint(v.Interface())})
	}
	return choices
}

// CheckChosen refuses v, a value or a list of them, when its type has choices and it is none of these.
func CheckChosen(v reflect.Value) error {
	choices, all := ChoicesOf(One(v.Type())), []reflect.Value{v}
	if len(choices) == 0 {
		return nil
	}
	if v.Kind() == reflect.Slice {
		all = nil
		for i := range v.Len() {
			all = append(all, v.Index(i))
		}
	}
	for _, one := range all {
		if value := ChoiceValue(one); !slices.ContainsFunc(choices, func(c Choice) bool { return c.Value == value }) {
			return fmt.Errorf("“%s” is not one of the choices", value)
		}
	}
	return nil
}

// IsList reports whether a field of type t has several values: []Section of a type with Choices, or references such as []media.ImageRef.
func IsList(t reflect.Type) bool {
	return t.Kind() == reflect.Slice && (HasChoices(t.Elem()) || IsRef(t.Elem()))
}

// NeedsColumn reports whether GORM cannot store such a list by itself. A type of the project may say how, as a driver.Valuer.
func NeedsColumn(t reflect.Type) bool {
	return IsList(t) && !reflect.PointerTo(t).Implements(reflect.TypeFor[driver.Valuer]())
}

// IsRef reports whether t is a media.ImageRef, a media.DocumentRef, a snippet.Ref or a page.Ref.
func IsRef(t reflect.Type) bool {
	_, ok := t.MethodByName("Get")
	return ok && t.Kind() == reflect.Uint && strings.HasPrefix(t.PkgPath(), "gotail.org/core/")
}

// One is the type of a single value of t: what t points to, or what is in the list.
func One(t reflect.Type) reflect.Type {
	if t.Kind() == reflect.Slice {
		return t.Elem()
	}
	return Base(t)
}

// ListText is such a list as a form and the column of a page have it: ["News","Sport"], and a number is a text there too, so that a query
// can look for "7" and does not find 17.
func ListText(list reflect.Value) string {
	values := make([]string, list.Len())
	for i := range values {
		values[i] = ChoiceValue(list.Index(i))
	}
	var out bytes.Buffer
	text := json.NewEncoder(&out)
	text.SetEscapeHTML(false) // or a query for "Sea & sun" would not find it
	_ = text.Encode(values)
	return strings.TrimSpace(out.String())
}

// SetList sets list to the values of such a text. They may also be numbers.
func SetList(list reflect.Value, text string) error {
	var values []json.RawMessage
	if text != "" {
		if err := json.Unmarshal([]byte(text), &values); err != nil {
			return errors.New("must be a list")
		}
	}
	all := reflect.Zero(list.Type())
	for _, raw := range values {
		one := reflect.New(list.Type().Elem()).Elem()
		if err := SetChoice(one, raw); err != nil {
			return err
		}
		all = reflect.Append(all, one)
	}
	list.Set(all)
	return nil
}

// ChoiceText is the value in JSON, "2" or 2, as a text.
func ChoiceText(raw json.RawMessage) (text string, err error) {
	if json.Unmarshal(raw, &text) == nil {
		return text, nil
	}
	var number json.Number
	err = json.Unmarshal(raw, &number)
	return number.String(), err
}

// SetChoice sets one to such a value, whatever JSON the type of the project makes of itself.
func SetChoice(one reflect.Value, raw json.RawMessage) error {
	text, err := ChoiceText(raw)
	if err != nil {
		return fmt.Errorf("cannot be “%s”", raw)
	}
	switch {
	case one.Kind() == reflect.String:
		one.SetString(text)
	case one.CanInt():
		var n int64
		n, err = strconv.ParseInt(text, 10, one.Type().Bits())
		one.SetInt(n)
	case one.CanUint():
		var n uint64
		n, err = strconv.ParseUint(text, 10, one.Type().Bits())
		one.SetUint(n)
	default:
		var n float64
		n, err = strconv.ParseFloat(text, one.Type().Bits())
		one.SetFloat(n)
	}
	if err != nil {
		return fmt.Errorf("cannot be “%s”", text)
	}
	return nil
}

// InJSON is ChoiceValue for JSON, 2 or "left".
func InJSON(v reflect.Value) any {
	if v.Kind() == reflect.String {
		return v.String()
	}
	return json.Number(ChoiceValue(v))
}

// SetStored is SetList for what is stored, which may be from before the field was a list: News is ["News"] then, and 7 is ["7"].
func SetStored(list reflect.Value, text string) error {
	if text != "" && text != "null" && !strings.HasPrefix(text, "[") {
		text = ListOf(list.Type(), text)
	}
	return SetList(list, text)
}

// ListOf is the JSON of a list with one value, or without any for a reference to nothing.
func ListOf(list reflect.Type, value string) string {
	if IsRef(list.Elem()) && value == "0" {
		return "[]"
	}
	out, _ := json.Marshal([]string{value})
	return string(out)
}

// IsListText reports whether a text is the JSON of a list, from before its field was a single choice.
func IsListText(text string) bool {
	return strings.HasPrefix(text, "[") && json.Unmarshal([]byte(text), new([]json.RawMessage)) == nil
}

// TagBy is the field in which an editor types the entries of f, a list of snippets, instead of choosing them:
//
//	Tags []snippet.Ref[Tag] `gotail:"tagby=Title"`
func TagBy(f reflect.StructField) (by reflect.StructField, ok bool) {
	name, has := Option(f.Tag, "tagby")
	if of := entryOf(f.Type); has && of != nil {
		by, ok = Find(of, name)
	}
	return by, ok
}

// entryOf is the struct behind a list of snippet.Ref, or nil.
func entryOf(t reflect.Type) reflect.Type {
	if t.Kind() != reflect.Slice || !IsRef(t.Elem()) {
		return nil
	}
	if _, ok := reflect.Zero(t.Elem()).Interface().(interface{ SnippetTable() string }); !ok {
		return nil
	}
	get, _ := t.Elem().MethodByName("Get")
	if of := Base(get.Type.Out(0)); of.Kind() == reflect.Struct {
		return of
	}
	return nil
}

// checkTagBy panics when no editor could type the entries of f.
func checkTagBy(t reflect.Type, f reflect.StructField) {
	name, has := Option(f.Tag, "tagby")
	if !has {
		return
	}
	of := entryOf(f.Type)
	if of == nil {
		panic(fmt.Sprintf("gotail: %s: the field %s has the tag gotail:%q, which is for a list of snippets, such as []snippet.Ref[Tag]", t, f.Name, f.Tag.Get("gotail")))
	}
	if len(strings.FieldsFunc(name, func(r rune) bool { return r == '|' || r == ' ' })) != 1 {
		panic(fmt.Sprintf("gotail: %s: the field %s has the tag gotail:%q, and tagby= takes the name of one field of %s", t, f.Name, f.Tag.Get("gotail"), of))
	}
	by, ok := Find(of, name)
	if !ok || Base(by.Type).Kind() != reflect.String || HasChoices(Base(by.Type)) || strings.HasPrefix(Base(by.Type).PkgPath(), "gotail.org/core/") {
		panic(fmt.Sprintf("gotail: %s: the field %s has the tag gotail:%q, but %s has no text field %q", t, f.Name, f.Tag.Get("gotail"), of, name))
	}
}

// checkList panics when GORM would refuse a list. In a page type GoTail gives it a column, see core/page/lists.go.
func checkList(t reflect.Type, f reflect.StructField) {
	if !NeedsColumn(f.Type) || option(f, "JSON") != "" || option(f, "SERIALIZER") != "" {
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

// checkColumn panics when GORM would refuse a list of texts or numbers, which it does without saying what to do.
func checkColumn(t reflect.Type, f reflect.StructField) {
	list := Base(f.Type)
	if list.Kind() != reflect.Slice || editable(f.Type) || option(f, "JSON")+option(f, "SERIALIZER")+option(f, "TYPE") != "" {
		return
	}
	of, sees := Base(list.Elem()), reflect.PointerTo(list) // which has the methods of both
	if of.Kind() != reflect.String && !isNumber(of.Kind()) || of == reflect.TypeFor[uint8]() || sees.Implements(reflect.TypeFor[driver.Valuer]()) || sees.Implements(reflect.TypeFor[schema.GormDataTypeInterface]()) {
		return
	}
	if IsList(reflect.SliceOf(of)) {
		panic(fmt.Sprintf("gotail: %s: the field %s has to be a []%s: without a pointer, it may stay empty as well", t, f.Name, of))
	}
	way := `store it with the tag gorm:"serializer:json"`
	if of.PkgPath() != "" {
		checkChoices(t, reflect.StructField{Name: f.Name, Type: of})
		way = fmt.Sprintf("give %s a method Choices() []%s for an editor to choose from, or %s", of, of.Name(), way)
	}
	panic(fmt.Sprintf("gotail: %s: GORM has no column for the field %s, a %s: %s", t, f.Name, f.Type, way))
}

// HasChoices reports whether a value of type t is one of a few, see Choices.
func HasChoices(t reflect.Type) bool {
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
	of := One(f.Type)
	for _, name := range []string{"Choices", "String"} { // which is what the labels come from
		_, ok := of.MethodByName(name)
		if _, isThere := reflect.PointerTo(of).MethodByName(name); isThere && !ok && (name == "Choices" && of.Kind() != reflect.Struct || HasChoices(of)) {
			panic(fmt.Sprintf("gotail: %s: the type of %s has %s only as a pointer: write func (%s) %[3]s()", t, f.Name, name, of.Name()))
		}
	}
	m, ok := of.MethodByName("Choices")
	if !ok {
		return
	}
	if !HasChoices(of) {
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
