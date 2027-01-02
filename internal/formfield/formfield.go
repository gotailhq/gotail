// Package formfield finds the struct fields that the admin's forms can edit.
package formfield

import (
	"errors"
	"fmt"
	"reflect"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"

	"gorm.io/gorm/schema"
	"gorm.io/gorm/utils"
)

var timeType = reflect.TypeOf(time.Time{})

// bookkeeping reports whether GORM fills in the field.
func bookkeeping(f reflect.StructField) bool {
	switch f.Name {
	case "ID", "CreatedAt", "UpdatedAt", "DeletedAt":
		return true
	}
	return utils.CheckTruth(option(f, "AUTOCREATETIME"), option(f, "AUTOUPDATETIME"))
}

func option(f reflect.StructField, name string) string {
	return schema.ParseTagSetting(f.Tag.Get("gorm"), ";")[name]
}

// ownForm holds the structs of gotail that a project embeds. Their forms are made by hand.
var ownForm = map[string]bool{"page.BasePage": true, "auth.User": true, "media.Image": true, "media.Document": true}

// Of lists the fields of struct type t, and of the structs it embeds, that a form can edit.
// It leaves out bookkeeping fields, those without a column or a control, and what HideKeys has hidden.
func Of(t reflect.Type) []reflect.StructField {
	return slices.DeleteFunc(stored(t), func(f reflect.StructField) bool { return bookkeeping(f) || IsHiddenKey(t, f) })
}

func stored(t reflect.Type) []reflect.StructField {
	return slices.DeleteFunc(withColumn(t), func(f reflect.StructField) bool { return !editable(f.Type) })
}

func withColumn(t reflect.Type) []reflect.StructField {
	if ownForm[t.String()] {
		return nil
	}
	var out []reflect.StructField
	for i := range t.NumField() {
		f := t.Field(i)
		if f.Anonymous && f.Type.Kind() == reflect.Struct {
			if !f.IsExported() {
				continue
			}
			for _, inner := range withColumn(f.Type) {
				inner.Index = append([]int{i}, inner.Index...)
				out = append(out, inner)
			}
		} else if f.IsExported() && hasColumn(f) {
			out = append(out, f)
		}
	}
	return out
}

// Option returns an option of a gotail tag, such as 5 for max in "min=0,max=5". date and time have no value.
func Option(tag reflect.StructTag, name string) (value string, has bool) {
	for option := range strings.SplitSeq(tag.Get("gotail"), ",") {
		if key, value, _ := strings.Cut(option, "="); strings.TrimSpace(key) == name {
			return strings.TrimSpace(value), true
		}
	}
	return "", false
}

// IsInSearch is false for a field with the tag gotail:"nosearch".
func IsInSearch(f reflect.StructField) bool {
	_, isHidden := Option(f.Tag, "nosearch")
	return !isHidden
}

// names reads the list of an option: "bold|link".
func names(tag reflect.StructTag, option string) (list []string, has bool) {
	value, has := Option(tag, option)
	if !has {
		return nil, false
	}
	return strings.FieldsFunc(value, func(r rune) bool { return r == '|' || r == ' ' }), true
}

// Was returns the name that a field had before: "was=summary".
func Was(tag reflect.StructTag) string {
	was, _ := Option(tag, "was")
	return was
}

// DateMode is "date", "time" or else "datetime", which is in the time zone of the server.
func DateMode(tag reflect.StructTag) string {
	for _, mode := range []string{"date", "time"} {
		if _, has := Option(tag, mode); has {
			return mode
		}
	}
	return "datetime"
}

// Offers is what the editor of a rich text offers: everything, unless Only is set, but nothing of Without.
type Offers struct {
	Only    []string `json:"only,omitzero"`
	Without []string `json:"without,omitempty"`
}

func (o Offers) IsAll() bool { return o.Only == nil && len(o.Without) == 0 }

func (o Offers) Allows(name string) bool {
	return (o.Only == nil || slices.Contains(o.Only, name)) && !slices.Contains(o.Without, name)
}

// Features reads the gotail tag of a rich text: "features=bold|link", or "without=table" for all but that.
func Features(f reflect.StructField) (allowed Offers) {
	if only, has := names(f.Tag, "features"); has {
		allowed.Only = append([]string{}, only...)
	}
	allowed.Without, _ = names(f.Tag, "without")
	return allowed
}

// Photos are what an image can be when nobody says more. An SVG has to be asked for: it is not cropped, and may not fit where a
// template has a place for a photo.
var Photos = []string{"png", "jpeg", "gif", "webp"}

// Formats reads the gotail tag of an image or a document, which then has to be one of these: "formats=svg|png".
func Formats(tag reflect.StructTag) (formats []string) {
	list, _ := names(tag, "formats")
	for _, name := range list {
		formats = append(formats, CanonicalExt(name))
	}
	return formats
}

// Base is t without its pointer.
func Base(t reflect.Type) reflect.Type {
	if t.Kind() == reflect.Pointer {
		return t.Elem()
	}
	return t
}

// CheckEmbedded panics when model type t embeds a struct that GORM would not store, or with a tag that would be ignored.
func CheckEmbedded(t reflect.Type) {
	for i := range t.NumField() {
		f := t.Field(i)
		if !f.Anonymous || f.Type.Kind() != reflect.Struct || ownForm[f.Type.String()] {
			continue
		}
		if !f.IsExported() {
			panic(fmt.Sprintf("gotail: %s embeds %s, whose fields GORM does not store: its name needs a capital letter", t, f.Name))
		}
		if tag := f.Tag.Get("gotail"); tag != "" {
			panic(fmt.Sprintf("gotail: %s embeds %s with the tag gotail:%q, which does nothing there: it belongs to a field of %[2]s", t, f.Name, tag))
		}
		CheckEmbedded(f.Type)
	}
}

// CheckFields panics when a form could not tell two fields of struct type t apart, or when a gotail
// tag would be ignored. taken are the names of the fields that the form has anyway.
func CheckFields(t reflect.Type, taken ...string) {
	called := map[string]string{}
	for _, f := range withColumn(t) {
		checkColumn(t, f)
	}
	for _, f := range Of(t) {
		name := Name(f)
		if slices.Contains(taken, name) {
			panic(fmt.Sprintf("gotail: %s: there is a field %[3]q already: give %[2]s another json tag", t, f.Name, name))
		}
		if other, twice := called[name]; twice {
			panic(fmt.Sprintf("gotail: %s: the fields %s and %s are both called %q: give one of them another json tag", t, other, f.Name, name))
		}
		called[name] = f.Name
		CheckField(t, f)
		checkList(t, f)
		if stream, ok := reflect.Zero(Base(f.Type)).Interface().(interface{ RegisterBlocks() }); ok {
			stream.RegisterBlocks()
		}
	}
}

// CheckField panics when no form could show field f of struct type t, or when its gotail tag would be ignored.
func CheckField(t reflect.Type, f reflect.StructField) {
	checkChoices(t, f)
	if ref, ok := reflect.Zero(One(f.Type)).Interface().(interface{ Check() error }); ok {
		if err := ref.Check(); err != nil {
			panic(fmt.Sprintf("gotail: %s: the field %s cannot be a %v", t, f.Name, err))
		}
	}
	if option, wrong := ignored(f.Tag.Get("gotail")); wrong {
		panic(fmt.Sprintf("gotail: %s: the field %s has the tag gotail:%q, and GoTail does not know %q: "+
			"a tag is date or time, or has min=, max=, step=, features=, without=, formats=, tagby=, nosearch, or was= with one name, with commas in between", t, f.Name, f.Tag.Get("gotail"), option))
	}
	var seen []string
	for option := range strings.SplitSeq(f.Tag.Get("gotail"), ",") {
		name, _, _ := strings.Cut(option, "=")
		name = strings.TrimSpace(name)
		if other := meantFor(name, f.Type); other != "" {
			panic(fmt.Sprintf("gotail: %s: the field %s has the tag gotail:%q, but %s is for %s", t, f.Name, f.Tag.Get("gotail"), name, other))
		} else if name != "" && slices.Contains(seen, name) {
			panic(fmt.Sprintf("gotail: %s: the field %s has the tag gotail:%q, and only the first %s= would count", t, f.Name, f.Tag.Get("gotail"), name))
		}
		seen = append(seen, name)
	}
	if min, max, _ := Limits(f); min != nil && max != nil && *min > *max {
		panic(fmt.Sprintf("gotail: %s: the field %s has the tag gotail:%q, where min is more than max", t, f.Name, f.Tag.Get("gotail")))
	}
	checkTagBy(t, f)
}

// meantFor says what an option of a gotail tag is for, when it would do nothing for a field of type t.
func meantFor(option string, t reflect.Type) (other string) {
	of, one := Base(t), One(t).String()
	isCount := isNumber(of.Kind()) && !IsRef(of)
	switch option {
	case "date", "time":
		if of != timeType {
			return "a time.Time"
		}
	case "min", "max":
		if option == "max" && of == reflect.TypeFor[string]() {
			return `a number or a list: a text has gorm:"size:80"`
		} else if !isCount && !IsList(t) {
			return "a number or a list"
		}
	case "step":
		if !isCount {
			return "a number"
		}
	case "features", "without":
		if of.String() != "richtext.RichText" {
			return "a richtext.RichText"
		}
	case "formats":
		if one != "media.ImageRef" && one != "media.DocumentRef" {
			return "an image or a document"
		}
	}
	return ""
}

// extension is what an upload can have as its own. Any other is stored as .bin, so a field for "*.pdf" or "image/png" would stay empty.
var extension = regexp.MustCompile(`^[a-z0-9]{1,9}$`)

func ignored(tag string) (option string, wrong bool) {
	if tag == "" {
		return "", false
	}
	isTime := DateMode(reflect.StructTag("gotail:"+strconv.Quote(tag))) != "datetime"
	for option := range strings.SplitSeq(tag, ",") {
		name, value, hasValue := strings.Cut(option, "=")
		switch strings.TrimSpace(name) {
		case "date", "time":
			wrong = hasValue
		case "min", "max", "step":
			_, err := strconv.ParseFloat(strings.TrimSpace(value), 64)
			wrong = err != nil || isTime
		case "features", "without":
			wrong = isTime
		case "formats":
			formats := Formats(reflect.StructTag("gotail:" + strconv.Quote(option)))
			wrong = isTime || len(formats) == 0 || slices.ContainsFunc(formats, func(format string) bool { return !extension.MatchString(format) })
		case "tagby": // see checkTagBy
		case "nosearch":
			wrong = hasValue
		case "was":
			wrong = len(strings.Fields(value)) != 1 || strings.Contains(value, "|")
		default:
			wrong = true
		}
		if wrong {
			return option, true
		}
	}
	return "", false
}

// CheckMethods panics when a method that a model may have is one that would be ignored.
func CheckMethods(model any, optional reflect.Type) {
	v := reflect.ValueOf(model)
	for i := range optional.NumMethod() {
		want := optional.Method(i)
		if has := v.MethodByName(want.Name); has.IsValid() && has.Type() != want.Type {
			panic(fmt.Sprintf("gotail: %T: the method %s has to be %s", model, want.Name, want.Type))
		} else if _, ok := reflect.PointerTo(v.Type()).MethodByName(want.Name); ok && !has.IsValid() {
			panic(fmt.Sprintf("gotail: %T has the method %s only as a pointer: register &%T{}", model, want.Name, model))
		}
	}
}

func hasColumn(f reflect.StructField) bool {
	option, _, _ := strings.Cut(f.Tag.Get("gorm"), ";")
	return option != "-" && option != "-:all"
}

// Writes reports whether GORM stores what a form has for f: in a new row, and in one that is there already. A tag such as <-:create or
// -> says so.
func Writes(f reflect.StructField) (isNew, isThere bool) {
	settings := schema.ParseTagSetting(f.Tag.Get("gorm"), ";")
	_, onlyReads := settings["->"]
	when, isSet := settings["<-"]
	if !isSet || when == "<-" {
		return isSet || !onlyReads, isSet || !onlyReads
	}
	return strings.Contains(when, "create"), strings.Contains(when, "update")
}

func editable(t reflect.Type) bool {
	if IsList(t) {
		return true
	}
	if t.Kind() == reflect.Pointer {
		t = t.Elem()
	}
	return t.Kind() == reflect.String || t.Kind() == reflect.Bool || isNumber(t.Kind()) || t == timeType || isStream(t)
}

// Stream is streamfield.DescribableSchema. That package has set it, because it needs this one.
var Stream reflect.Type

// isStream reports whether t is a list of blocks: a streamfield.Schema, or a type that embeds one.
func isStream(t reflect.Type) bool {
	return Stream != nil && t.Kind() == reflect.Struct && t.Implements(Stream)
}

func isNumber(k reflect.Kind) bool {
	return k >= reflect.Int && k <= reflect.Uint64 || k == reflect.Float32 || k == reflect.Float64
}

// CanFilter reports whether the values of f are ones to choose from, so that a list can be narrowed by it.
func CanFilter(f reflect.StructField) bool {
	t := Base(f.Type)
	isDay := t == reflect.TypeFor[time.Time]() && DateMode(f.Tag) != "time"
	return hasColumn(f) && (HasChoices(One(t)) || IsRef(One(t)) || t.Kind() == reflect.Bool || isDay)
}

// IsOwnList reports whether the project stores a list in a way of its own, such as News,Sport, and not as JSON.
func IsOwnList(f reflect.StructField) bool {
	_, by, has := strings.Cut(strings.ToLower(f.Tag.Get("gorm")), "serializer:")
	return !NeedsColumn(f.Type) || has && !strings.HasPrefix(by, "json")
}

// Name is the field's name in a form: its json name, or else its Go name.
func Name(f reflect.StructField) string {
	if name, _, _ := strings.Cut(f.Tag.Get("json"), ","); name != "" && name != "-" {
		return name
	}
	return f.Name
}

// Names returns the names, in Go and in forms, of the fields of struct type t, and more.
func Names(t reflect.Type, more ...string) map[string]bool {
	names := map[string]bool{}
	for _, name := range more {
		names[name] = true
	}
	for i := range t.NumField() {
		names[t.Field(i).Name], names[Name(t.Field(i))] = true, true
	}
	return names
}

// Label is what people call the field: its label tag, or else its Go name in words.
func Label(f reflect.StructField) string {
	if label := f.Tag.Get("label"); label != "" {
		return label
	}
	return Words(f.Name)
}

// Words takes a Go name apart: "SKUCode" is "SKU Code".
func Words(goName string) string {
	name := []rune(goName)
	var out strings.Builder
	for i, r := range name {
		if i > 0 && unicode.IsUpper(r) && (!unicode.IsUpper(name[i-1]) || i+1 < len(name) && unicode.IsLower(name[i+1])) {
			out.WriteByte(' ')
		}
		out.WriteRune(r)
	}
	return out.String()
}

// Find looks up a form field of t by its Go name or its form name.
func Find(t reflect.Type, name string) (reflect.StructField, bool) {
	return find(Of(t), name)
}

func FindAny(t reflect.Type, name string) (reflect.StructField, bool) {
	if f, ok := t.FieldByName(name); ok && f.IsExported() {
		return f, true
	}
	return find(stored(t), name)
}

func find(fields []reflect.StructField, name string) (reflect.StructField, bool) {
	i := slices.IndexFunc(fields, func(f reflect.StructField) bool { return f.Name == name || Name(f) == name })
	if i < 0 {
		return reflect.StructField{}, false
	}
	return fields[i], true
}

// Required reports whether a field must have a value. A pointer makes any field optional, unless
// its column allows no null. A switch and a list of blocks always have one, any other list may be
// empty unless its tag says min=1, and a new time with a default gets it from the database.
func Required(f reflect.StructField, empty bool) bool {
	switch kind := f.Type.Kind(); {
	case kind == reflect.Pointer:
		return utils.CheckTruth(option(f, "NOT NULL"), option(f, "NOTNULL"))
	case f.Type == timeType:
		return !empty || option(f, "DEFAULT") == ""
	case IsList(f.Type):
		min, _, _ := Limits(f)
		return min != nil && *min > 0
	default:
		return kind == reflect.String || isNumber(kind)
	}
}

// Missing reports whether v, the value of the required field f, is none.
func Missing(f reflect.StructField, v reflect.Value) bool {
	if one := reflect.Indirect(v); len(Choices(f)) > 0 { // "" and 0 stand for none, unless they are a choice
		return !one.IsValid() || one.IsZero() && CheckChosen(one) != nil
	}
	if IsList(f.Type) {
		return v.Len() == 0
	}
	return v.IsZero() && !isCount(f)
}

// isCount reports whether f is a number for which 0 is a value. In a media.ImageRef or the like it
// means that nothing is chosen, and outside of the limits that nobody has typed a number yet.
func isCount(f reflect.StructField) bool {
	min, max, _ := Limits(f)
	return isNumber(f.Type.Kind()) && !IsRef(f.Type) && (min == nil || *min <= 0) && (max == nil || *max >= 0)
}

// Limits reads a gotail tag like "min=0,max=5,step=0.01". min and max are enforced
// on save; step only steers the control.
func Limits(f reflect.StructField) (min, max, step *float64) {
	number := func(option string) *float64 {
		value, _ := Option(f.Tag, option)
		n, err := strconv.ParseFloat(value, 64)
		if err != nil {
			return nil
		}
		return &n
	}
	return number("min"), number("max"), number("step")
}

func CheckHidden(owner string, f reflect.StructField) {
	if !Required(f, true) || isCount(f) {
		return
	}
	way := "make it a *" + f.Type.String()
	switch f.Type.Kind() {
	case reflect.Pointer:
		way = "allow null"
	case reflect.Slice:
		way = "leave out min="
	}
	panic(fmt.Sprintf("%s EditFields hides required field %q: show it, or %s", owner, f.Name, way))
}

// Convert returns val as a t, or as what t points to. It refuses a number that would change.
func Convert(t reflect.Type, val any) (reflect.Value, bool) {
	if t.Kind() == reflect.Pointer {
		t = t.Elem()
	}
	v := reflect.ValueOf(val)
	if !v.IsValid() {
		return v, false
	}
	switch {
	case v.Type() == t:
		return v, true
	case v.Kind() == t.Kind() && (v.Kind() == reflect.String || v.Kind() == reflect.Bool):
		return v.Convert(t), true
	case !isNumber(v.Kind()) || !isNumber(t.Kind()):
		return v, false
	}
	out := v.Convert(t)
	if t.Kind() == reflect.Float32 && v.Kind() == reflect.Float64 {
		return out, true // 0.1 is not exact in either
	}
	return out, out.Convert(v.Type()).Equal(v) && negative(out) == negative(v)
}

func negative(v reflect.Value) bool {
	return v.CanInt() && v.Int() < 0 || v.CanFloat() && v.Float() < 0
}

// SetDefaults writes a type's declared defaults onto model, a pointer. Registration has checked them.
func SetDefaults(model any, defaults map[string]any) {
	v := reflect.ValueOf(model).Elem()
	for name, val := range defaults {
		f, ok := Find(v.Type(), name)
		if !ok {
			continue
		}
		value, ok := Convert(f.Type, val)
		if !ok {
			continue
		}
		field := v.FieldByIndex(f.Index)
		if field.Kind() == reflect.Pointer {
			field.Set(reflect.New(f.Type.Elem()))
			field = field.Elem()
		}
		field.Set(value)
	}
}

// TimeLayouts holds the accepted forms of each date mode. Values are written in the first.
var TimeLayouts = map[string][]string{
	"date":     {"2006-01-02"},
	"time":     {"15:04", "15:04:05"},
	"datetime": {"2006-01-02T15:04:05", "2006-01-02T15:04", "2006-01-02", time.RFC3339},
}

// ParseTime reads a time in a form, where an empty one is none. One without a date is on 2000-01-01: in year 1, midnight would be the
// zero time, which stands for no value.
func ParseTime(mode, text string) (time.Time, error) {
	if text == "" {
		return time.Time{}, nil
	}
	zone := time.UTC
	switch mode {
	case "datetime":
		zone = time.Local
	case "date":
		text, _, _ = strings.Cut(text, "T") // in an old version, from when the field had a time as well
	}
	for _, layout := range TimeLayouts[mode] {
		t, err := time.ParseInLocation(layout, text, zone)
		if err != nil {
			continue
		}
		if mode == "time" {
			t = t.AddDate(2000, 0, 0)
		}
		return t, nil
	}
	if mode == "datetime" {
		return time.Time{}, errors.New("must be a date and time")
	}
	return time.Time{}, fmt.Errorf("must be a %s", mode)
}
