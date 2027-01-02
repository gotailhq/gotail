package streamfield

import (
	"bytes"
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"slices"
	"strings"
	"sync"
	"time"

	"gotail.org/internal/formfield"
)

// A block can be a struct of the project, whose fields are its form, like those of a page:
//
//	type FactBox struct {
//		Title     string
//		Text      string `gorm:"type:text"`
//		Important bool
//	}
//
//	func (FactBox) Type() string         { return "fact_box" }
//	func (FactBox) TemplatePath() string { return "templates/blocks/fact_box.html" }
//
// It is stored as {"title":…,"text":…,"important":…}. A block with a method Describe, or with JSON of its own, sees to all that itself.
type form struct {
	fields []field
	names  map[string]bool // in the stored JSON
	// What a value may be stored under from before, see alike, and the name of its field now. Those in was are from a tag gotail:"was=…".
	before, was map[string]string
	// Fields whose old name another one has now. They are always in the JSON, or what the other one has would be read as theirs.
	marked []string
}

type field struct {
	reflect.StructField
	name   string // in the stored JSON
	isIn   bool   // the field is a block itself
	isMenu bool   // the type has Choices, also for a list
	look   Block  // how the admin edits and checks any other value, or nil if it cannot
	refers string // what the number in it stands for, or each one of a list, such as "image"
}

// Look returns the block that the admin edits a field of such a struct with, and what the number in it stands for, if it stands for a
// record. It returns nil for a type that has no form.
type Look func(f reflect.StructField) (b Block, refers string)

var lookOf Look

// UseLooks is for the package of GoTail's own blocks, which needs this one.
func UseLooks(look Look) { lookOf = look }

func init() { formfield.Stream = reflect.TypeFor[DescribableSchema]() }

var forms sync.Map // reflect.Type -> *form

// formOf returns nil when b is no such struct.
func formOf(b Block) *form {
	if _, ok := b.(*Unknown); ok {
		return nil
	}
	t := reflect.Indirect(reflect.ValueOf(b)).Type()
	if known, ok := forms.Load(t); ok {
		return known.(*form)
	}
	var made *form
	if t.Kind() == reflect.Struct && t.PkgPath() != ours && !hasOwnWay(t) {
		made = newForm(t)
	}
	if lookOf != nil {
		forms.Store(t, made)
	}
	return made
}

func hasOwnWay(t reflect.Type) bool {
	at := reflect.PointerTo(t)
	for _, own := range []reflect.Type{
		reflect.TypeFor[Describer](), reflect.TypeFor[ScalarBlock](), reflect.TypeFor[NestedCanonicaliser](),
		reflect.TypeFor[json.Marshaler](), reflect.TypeFor[json.Unmarshaler](),
	} {
		if at.Implements(own) {
			return true
		}
	}
	return false
}

var block = reflect.TypeFor[Block]()

func newForm(t reflect.Type) *form {
	fields := formfield.OfBlock(t)
	made, shown := &form{names: map[string]bool{}, before: map[string]string{}, was: map[string]string{}}, len(fields) == 0
	for _, f := range fields {
		known := field{StructField: f, name: formfield.BlockName(f), isIn: reflect.PointerTo(formfield.Base(f.Type)).Implements(block), isMenu: formfield.HasChoices(formfield.One(f.Type))}
		made.names[known.name], made.before[alike(f.Name)] = true, known.name
		if was := formfield.Was(f.Tag); was != "" {
			made.was[alike(was)] = known.name
		}
		if !known.isIn && lookOf != nil {
			known.look, known.refers = lookOf(f)
		}
		shown = shown || known.isIn || known.look != nil
		made.fields = append(made.fields, known)
	}
	for _, f := range made.fields {
		if name := made.was[alike(f.name)]; name != "" && name != f.name {
			made.marked = append(made.marked, name)
		}
	}
	if !shown {
		return nil // the admin has a box for its JSON
	}
	return made
}

// alike is what the names that one field can have in JSON have in common: "days_left", "DaysLeft" and "daysLeft". Before v0.1.4, a block of the project
// was stored with the names in Go.
func alike(name string) string { return strings.ToLower(strings.ReplaceAll(name, "_", "")) }

// in returns the block that stands for field f of b, or nil if the admin cannot show it.
func (f *field) in(b Block) Block {
	if !f.isIn {
		return f.look
	}
	v := reflect.Indirect(reflect.ValueOf(b)).FieldByIndex(f.Index)
	if v.Kind() == reflect.Pointer && !v.IsNil() {
		return v.Interface().(Block)
	}
	at := reflect.New(formfield.Base(f.Type))
	if v.Kind() != reflect.Pointer {
		at.Elem().Set(v)
	}
	return at.Interface().(Block)
}

func (f *field) isOptional() bool { return f.Type.Kind() == reflect.Pointer }

// split takes stored JSON apart, and gives every value the name and the form that its field has now.
func (o *form) split(payload json.RawMessage) (values map[string]json.RawMessage, isChanged bool, err error) {
	if isNothing(payload) {
		return map[string]json.RawMessage{}, false, nil
	}
	if err := json.Unmarshal(payload, &values); err != nil {
		return nil, false, err
	}
	isRenamed := o.rename(values)
	isChanged = o.mark(values) || isRenamed
	for _, f := range o.fields {
		if value, isThere := values[f.name]; isThere {
			if now := f.fit(value); !bytes.Equal(now, value) {
				values[f.name], isChanged = now, true
			}
		}
	}
	return values, isChanged, nil
}

// rename gives what is stored under a name from before the one that its field has now.
func (o *form) rename(values map[string]json.RawMessage) (isChanged bool) {
	isNew := map[string]bool{}
	for more := len(o.was); more >= 0; more-- { // a name may be free only after what had it before has got another
		for key, value := range values {
			if o.names[key] && len(o.was) == 0 {
				continue
			}
			name := o.was[alike(key)]
			if name == "" && !o.names[key] {
				name = o.before[alike(key)]
			}
			_, isTaken := values[name]
			if name == "" || isNew[key] || isTaken && (o.names[key] || more > 0) {
				continue
			}
			if !isTaken {
				values[name], isNew[name] = value, true
			}
			delete(values, key)
			isChanged = true
		}
	}
	return isChanged
}

func (o *form) mark(values map[string]json.RawMessage) (isChanged bool) {
	for _, name := range o.marked {
		if _, isThere := values[name]; !isThere {
			values[name], isChanged = json.RawMessage("null"), true
		}
	}
	return isChanged
}

// fit gives a value the form that its field has now. The field may have had another type before: one author is a list with this author then, or
// the other way round, and "4.50" the number 4.50. The admin also sends texts for a menu of numbers.
func (f *field) fit(value json.RawMessage) json.RawMessage {
	if f.look == nil || isNothing(value) {
		return value
	}
	if list, isStream := reflect.New(formfield.Base(f.Type)).Interface().(DescribableSchema); isStream && value[0] == '"' { // a text is the first block, as in a field of a page
		if json.Unmarshal(value, list) == nil {
			value, _ = json.Marshal(list)
		}
		return value
	}
	one, isList := formfield.One(f.Type), formfield.IsList(f.Type)
	_, isSnippet := reflect.Zero(one).Interface().(interface{ SnippetTable() string })
	if !isList && value[0] == '[' && (f.isMenu || f.refers != "") { // of several, the first one stays
		var all []json.RawMessage
		if json.Unmarshal(value, &all) != nil || len(all) == 0 {
			return json.RawMessage("null")
		}
		value = all[0]
	}
	switch {
	case isList && value[0] == '[':
		var all []json.RawMessage
		if json.Unmarshal(value, &all) == nil {
			for i := range all {
				all[i] = f.fitOne(one, idIn(all[i]))
			}
			value, _ = json.Marshal(all)
		}
	case isList && (isSnippet || value[0] != '{'): // {"values":["left"]} is from before several choices were stored bare
		if value = f.fitOne(one, idIn(value)); f.refers != "" && string(value) == "0" {
			return json.RawMessage("[]") // nobody has chosen one
		}
		return slices.Concat(json.RawMessage("["), value, json.RawMessage("]"))
	case isSnippet && value[0] != '{':
		value, _ = json.Marshal(map[string]any{"snippet_type": f.refers, "snippet_id": value})
	case !isList:
		return f.fitOne(one, value)
	}
	return value
}

// idIn is 7 for {"snippet_type":"authors","snippet_id":7}, which is how one snippet is stored. A list has only the numbers.
func idIn(value json.RawMessage) json.RawMessage {
	var ref struct {
		ID json.RawMessage `json:"snippet_id"`
	}
	if len(value) > 0 && value[0] == '{' && json.Unmarshal(value, &ref) == nil && ref.ID != nil {
		return ref.ID
	}
	return value
}

func (f *field) fitOne(t reflect.Type, value json.RawMessage) json.RawMessage {
	if isNothing(value) {
		return value
	}
	kind, text := t.Kind(), bytes.Trim(value, `"`)
	switch isText := len(text) < len(value); {
	case kind >= reflect.Int && kind <= reflect.Float64 && isText && strings.ContainsRune("-0123456789", rune(text[0])) && json.Valid(text):
		return text

	case kind == reflect.String && !isText && value[0] != '{' && value[0] != '[':
		return slices.Concat(json.RawMessage(`"`), value, json.RawMessage(`"`))
	case t == reflect.TypeFor[time.Time]() && isText:
		mode := formfield.DateMode(f.Tag)
		if at, err := formfield.ParseTime(mode, string(text)); err == nil && mode != "time" && len(text) != len(formfield.TimeLayouts[mode][0]) {
			value, _ = f.write(reflect.ValueOf(at)) // a day has got a time, or the other way round
		}
	}
	return value
}

// isNothing is true for what the admin sends for an empty text, number or date.
func isNothing(value json.RawMessage) bool {
	return len(value) == 0 || string(value) == "null" || string(value) == `""`
}

// read fills in b, a pointer to such a struct, with what split returns. What is not there is empty: a value in the list of blocks is for new
// ones. So is what cannot be read, and the error says why.
func (o *form) read(b Block, values map[string]json.RawMessage) error {
	at := reflect.ValueOf(b).Elem()
	var failed []error
	for i := range o.fields {
		f := &o.fields[i]
		if err := f.read(b, at.FieldByIndex(f.Index), values[f.name]); err != nil {
			failed = append(failed, fmt.Errorf("%s: %w", formfield.Label(f.StructField), inWords(err)))
		}
	}
	return errors.Join(failed...)
}

func (f *field) read(b Block, v reflect.Value, value json.RawMessage) error {
	if f.isIn {
		declared := f.in(b)
		if isNothing(value) && !f.isOptional() && formOf(declared) == nil { // it is empty, and not as a new one starts
			empty, _ := json.Marshal(reflect.New(reflect.TypeOf(declared).Elem()).Interface())
			if _, err := Decode(declared, empty); err == nil { // a block of the project may not read that
				value = empty
			}
		}
		inner, err := Decode(declared, value)
		if v.SetZero(); inner == nil {
			return err
		}
		if !f.isOptional() {
			v.Set(reflect.ValueOf(inner).Elem())
		} else if !isBlank(declared, value) {
			v.Set(reflect.ValueOf(inner))
		}
		return err
	}
	v.SetZero()
	if isNothing(value) {
		return nil
	}
	to := v
	if f.isOptional() {
		to = reflect.New(f.Type.Elem()).Elem()
	}
	if err := f.readValue(to, value); err != nil {
		return err
	}
	if f.isOptional() && (f.refers == "" || !to.IsZero()) {
		v.Set(to.Addr())
	}
	return nil
}

func (f *field) readValue(to reflect.Value, value json.RawMessage) error {
	switch {
	case to.Type() == reflect.TypeFor[time.Time]():
		var text string
		if err := json.Unmarshal(value, &text); err != nil {
			return err
		}
		t, err := formfield.ParseTime(formfield.DateMode(f.Tag), text)
		to.Set(reflect.ValueOf(t))
		return err
	case f.refers != "" && to.Kind() != reflect.Slice && value[0] == '{': // a snippet
		var ref struct {
			ID uint `json:"snippet_id"`
		}
		err := json.Unmarshal(value, &ref)
		to.SetUint(uint64(ref.ID))
		return err
	}
	err := json.Unmarshal(value, to.Addr().Interface())
	switch { // the type of a menu may have a JSON of its own, such as "high" for 2, and the admin sends the 2
	case err == nil || !f.isMenu:
	case to.Kind() == reflect.Slice && formfield.SetList(to, string(value)) == nil:
		return nil
	case to.Kind() != reflect.Slice && formfield.SetChoice(to, value) == nil:
		return nil
	}
	return err
}

// write is the JSON of b.
func (o *form) write(b Block) (json.RawMessage, error) {
	at := reflect.Indirect(reflect.ValueOf(b))
	values := make(map[string]json.RawMessage, len(o.fields))
	for i := range o.fields {
		f := &o.fields[i]
		v := at.FieldByIndex(f.Index)
		if f.isOptional() {
			if v.IsNil() {
				continue
			}
			v = v.Elem()
		}
		value, err := f.write(v)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", f.Name, err)
		}
		values[f.name] = value
	}
	o.mark(values)
	return json.Marshal(values)
}

func (f *field) write(v reflect.Value) (json.RawMessage, error) {
	if f.isIn {
		at := reflect.New(v.Type())
		at.Elem().Set(v)
		return Encode(at.Interface().(Block))
	}
	switch x := v.Interface().(type) {
	case time.Time:
		if x.IsZero() {
			return json.RawMessage(`""`), nil
		}
		mode := formfield.DateMode(f.Tag)
		if mode == "datetime" {
			x = x.Local()
		}
		return json.Marshal(x.Format(formfield.TimeLayouts[mode][0]))
	case interface{ SnippetTable() string }:
		return json.Marshal(map[string]any{"snippet_type": x.SnippetTable(), "snippet_id": v.Uint()})
	}
	if formfield.IsList(v.Type()) { // JSON makes one text of a []uint8
		all := make([]any, v.Len())
		for i := range all {
			all[i] = formfield.InJSON(v.Index(i))
		}
		return json.Marshal(all)
	}
	if f.isMenu {
		if formfield.Missing(f.StructField, v) { // or the admin would show a 0 that nobody can choose
			return json.RawMessage(`""`), nil
		}
		return json.Marshal(formfield.InJSON(v))
	}
	return json.Marshal(v.Interface())
}

// Encode is the JSON of a block as it is stored. Decode reads it.
func Encode(b Block) (json.RawMessage, error) {
	if unknown, ok := b.(*Unknown); ok {
		return unknown.Stored.Value, nil
	}
	if own := formOf(b); own != nil {
		return own.write(b)
	}
	value, err := json.Marshal(b)
	return FlatPayload(b, value), err
}

// Inside lets change work on the values inside a block, together with the block that stands for each of them. ok is false when b has none.
func Inside(b Block, payload json.RawMessage, change CanonicaliseFunc) (changed json.RawMessage, ok bool) {
	if nested, is := b.(NestedCanonicaliser); is {
		return nested.CanonicaliseNested(payload, change), true
	}
	if own := formOf(b); own != nil {
		return own.change(b, payload, change), true
	}
	return payload, false
}

func (o *form) change(b Block, payload json.RawMessage, change CanonicaliseFunc) json.RawMessage {
	values, isChanged, err := o.split(payload)
	if err != nil {
		return payload
	}
	for i := range o.fields {
		f := &o.fields[i]
		inner := f.in(b)
		value, isThere := values[f.name]
		if !isThere || inner == nil {
			continue
		}
		next := f.fit(change(inner, value))
		if f.isIn && f.isOptional() && isBlank(inner, next) { // it stays missing when the code lets a new one start with something else
			next = json.RawMessage("null")
		}
		if !bytes.Equal(next, value) {
			values[f.name], isChanged = next, true
		}
	}
	if !isChanged {
		return payload
	}
	out, err := json.Marshal(values)
	if err != nil {
		return payload
	}
	return out
}

// isBlank reports whether nobody has filled in a field that is a block itself. With several fields, it can also be as a new one starts: a button
// with the text "Read more" and no page is none.
func isBlank(declared Block, value json.RawMessage) bool {
	if isNothing(value) {
		return true
	}
	b, err := Decode(declared, value)
	if err != nil {
		return false
	}
	_, isOne := scalarKey(declared)
	is, _ := Encode(b)
	empty, _ := Encode(reflect.New(reflect.TypeOf(b).Elem()).Interface().(Block))
	start, _ := Encode(declared)
	return bytes.Equal(is, empty) || !isOne && bytes.Equal(is, start)
}

// isMissing reports whether a page with this value cannot go online yet. The rule is that of the fields of a page.
func (f *field) isMissing(inner Block, value json.RawMessage) bool {
	if f.isIn {
		if _, isOne := scalarKey(inner); !isOne || f.isOptional() || !isBlank(inner, value) {
			return false
		}
		kind := DescribeBlock(inner).Kind
		return kind != "checkbox" && kind != "multi_choice"
	}
	if f.isOptional() || !formfield.Required(f.StructField, true) {
		return false
	}
	v := reflect.New(f.Type).Elem()
	return isNothing(value) || f.readValue(v, value) == nil && formfield.Missing(f.StructField, v)
}

// check is ValidatePayload.
func (o *form) check(b Block, payload json.RawMessage) error {
	values, _, err := o.split(payload)
	if err != nil { // from before the project had this struct. The rest of the page can go on as a draft
		return errors.New("its form has changed, and the old content doesn't fit any more. Fill it in again, or remove the block")
	}
	var unfinished error
	for i := range o.fields {
		f := &o.fields[i]
		inner, value := f.in(b), values[f.name]
		if inner == nil {
			continue
		}
		var err error
		switch {
		case f.isMissing(inner, value):
			err = errors.New("it is required")
		case f.isIn && !f.isOptional() || !f.isIn && !isNothing(value) || f.isIn && !isBlank(inner, value):
			err = ValidatePayload(inner, value)
		}
		if err != nil {
			err = fmt.Errorf("%s: %w", formfield.Label(f.StructField), err)
			if Unusable(err) {
				return err
			}
			unfinished = cmp.Or(unfinished, err)
		}
	}
	if unfinished != nil {
		return unfinished
	}
	full := cloneBlock(b)
	if err := o.read(full, values); err != nil {
		return unusable{err}
	}
	return Validate(full)
}

// keep takes of each field what part returns, and leaves out the others.
func (o *form) keep(b Block, payload json.RawMessage, part func(Block, json.RawMessage) (json.RawMessage, bool)) (json.RawMessage, bool) {
	values, _, err := o.split(payload)
	if err != nil {
		return nil, false
	}
	for i := range o.fields {
		f := &o.fields[i]
		value, isThere := values[f.name]
		inner := f.in(b)
		if !isThere || inner == nil {
			continue
		}
		if kept, ok := part(inner, value); ok {
			values[f.name] = kept
		} else {
			delete(values, f.name)
		}
	}
	o.mark(values)
	out, err := json.Marshal(values)
	return out, err == nil
}

// refer names the records in b, see ReferringBlock.
func (o *form) refer(b Block, add func(kind string, id uint)) {
	at := reflect.Indirect(reflect.ValueOf(b))
	for i := range o.fields {
		f := &o.fields[i]
		v := reflect.Indirect(at.FieldByIndex(f.Index))
		switch {
		case !v.IsValid():
		case f.refers != "" && v.Kind() == reflect.Slice:
			for i := range v.Len() {
				add(f.refers, uint(v.Index(i).Uint()))
			}
		case f.refers != "":
			add(f.refers, uint(v.Uint()))
		case f.isIn:
			refer(f.in(b), add)
		default:
			if known, ok := v.Interface().(ReferringBlock); ok {
				known.References(add)
			}
		}
	}
}

func refer(b Block, add func(kind string, id uint)) {
	if known, ok := b.(ReferringBlock); ok {
		known.References(add)
	} else if b != nil {
		if own := formOf(b); own != nil {
			own.refer(b, add)
		}
	}
}

// describe is DescribeBlock. A value that b has in the list of blocks is what a new one starts with.
func (o *form) describe(b Block) BlockView {
	v := ViewOf(b, "struct")
	v.Fields = []BlockField{}
	at := reflect.Indirect(reflect.ValueOf(b))
	var labels []string
	kinds := map[string]int{}
	for i := range o.fields {
		f := &o.fields[i]
		inner := f.in(b)
		if inner == nil {
			continue
		}
		in := BlockField{Name: f.name, Label: formfield.Label(f.StructField), Help: f.Tag.Get("help"), Block: DescribeBlock(inner), NoSearch: !formfield.IsInSearch(f.StructField)}
		in.Required, in.Optional = f.isMissing(inner, nil), f.isIn && f.isOptional()
		if start := reflect.Indirect(at.FieldByIndex(f.Index)); start.IsValid() && !start.IsZero() {
			in.Default, _ = f.write(start)
		} else if start.IsValid() && in.Block.Kind == "number" && !f.isIn && !formfield.Missing(f.StructField, start) {
			in.Default = 0
		}
		v.Fields = append(v.Fields, in)
		labels = append(labels, in.Label)
		kinds[cmp.Or(in.Block.Of, in.Block.Kind)]++
	}
	if v.Description == "" && len(labels) > 0 {
		v.Description = labels[0] + strings.ToLower(strings.Join(append([]string{""}, labels[1:]...), ", "))
	}
	if v.Icon == "" {
		switch v.Icon = "panel"; {
		case kinds["image_chooser"] > 0:
			v.Icon = "image"
		case kinds["stream"] > 1:
			v.Icon = "columns"
		case kinds["url"]+kinds["page_chooser"] > 0:
			v.Icon = "button"
		}
	}
	return v
}
