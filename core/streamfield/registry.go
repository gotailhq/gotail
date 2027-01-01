package streamfield

import (
	"cmp"
	"fmt"
	"maps"
	"reflect"
	"slices"
	"strings"
	"sync"

	"gotail.org/internal/formfield"
)

var (
	regMu    sync.RWMutex
	blockReg = map[string]Block{}
)

// RegisterBlock registers a block under its Type(), with its settings, and returns it. A struct of the project does not need it: GoTail
// registers what the lists of blocks have.
func RegisterBlock(b Block) Block {
	if b == nil {
		panic("streamfield: cannot register nil block")
	}
	checkMethods(b)
	regMu.Lock()
	defer regMu.Unlock()
	if there, exists := blockReg[b.Type()]; exists && !isSame(there, b) {
		panic(fmt.Sprintf("streamfield: block type %q already registered", b.Type()))
	}
	blockReg[b.Type()] = b
	return b
}

// isSame reports whether both are the same struct of the project.
func isSame(a, b Block) bool {
	t := reflect.Indirect(reflect.ValueOf(a)).Type()
	return t == reflect.Indirect(reflect.ValueOf(b)).Type() && t.PkgPath() != ours
}

func checkMethods(b Block) {
	typeID := b.Type()
	if typeID == "" {
		panic("streamfield: block has empty Type()")
	}
	v := reflect.ValueOf(b)
	if v.Kind() != reflect.Pointer {
		v = reflect.New(v.Type()) // which is what a page works with, see cloneBlock
	}
	for name, wanted := range map[string]string{ // by their names, because the package of the first one imports this one
		"GetContext":   "func(*gotail.Request) (interface {}, error)",
		"Meta":         "func() streamfield.BlockMeta",
		"RenderPublic": "func(context.Context) (template.HTML, error)",
		"TemplatePath": "func() string",
		"Validate":     "func() error",
	} {
		if m := v.MethodByName(name); m.IsValid() && m.Type().String() != wanted {
			panic(fmt.Sprintf("streamfield: %T: the method %s has to be %s", b, name, wanted))
		}
	}
}

// RegisterBlocks registers the blocks that the schema allows, and those inside of them. GoTail calls it for the fields of every type that
// is registered. It panics when one of the blocks cannot work.
func (s Schema[T]) RegisterBlocks() { registerAll(s.AllowedBlocks(), nil) }

func registerAll(list []Block, above []reflect.Type) {
	for _, b := range list {
		if b == nil {
			panic("streamfield: a list of blocks has nil in it")
		}
		regMu.RLock()
		there, exists := blockReg[b.Type()]
		regMu.RUnlock()
		if t := reflect.TypeOf(b); !exists {
			RegisterBlock(b)
		} else if reflect.Indirect(reflect.ValueOf(there)).Type() != reflect.Indirect(reflect.ValueOf(b)).Type() {
			panic(fmt.Sprintf("streamfield: %T and %s have both the Type() %q, which is stored with the content: give one of them another", there, t, b.Type()))
		}
		checkInside(b, above)
	}
}

// plainTypes say the same as these blocks do. In a template, a field with one of the blocks would have neither a size of its picture nor be
// false when it is off.
var plainTypes = map[string]string{
	"blocks.RichTextBlock": "richtext.RichText", "blocks.ImageChooserBlock": "media.ImageRef", "blocks.DocumentChooserBlock": "media.DocumentRef",
	"blocks.PageChooserBlock": "page.Ref[page.Any]", "blocks.BooleanBlock": "bool", "blocks.IntegerBlock": "int", "blocks.FloatBlock": "float64",
}

// checkInside does the same with what is inside of b. above are the structs that b is in.
func checkInside(b Block, above []reflect.Type) {
	if holder, ok := b.(interface{ AllowedBlocks() []Block }); ok {
		registerAll(holder.AllowedBlocks(), above)
	}
	v := reflect.Indirect(reflect.ValueOf(b))
	t := v.Type()
	if _, ok := b.(Describer); ok && t.PkgPath() != ours && DescribeBlock(b).Type != b.Type() {
		panic(fmt.Sprintf("gotail: the form of %s is that of %q, which is another block: if the struct embeds that one, give it a name there, such as Quote blocks.BlockQuoteBlock", t, DescribeBlock(b).Type))
	}
	own := formOf(b)
	if own == nil {
		if name := hiddenIn(t, nil); name != "" && t.PkgPath() != ours {
			panic(fmt.Sprintf("gotail: %s: the field %s has the tag gotail:\"nosearch\", which does nothing in a block without a form of GoTail", t, name))
		}
		return
	}
	if slices.Contains(above, t) {
		panic(fmt.Sprintf("gotail: %s can be put inside of itself, and that has no end: give the inner list other blocks", t))
	}
	above, called := append(slices.Clip(above), t), map[string]string{}
	for i := range own.fields {
		f := &own.fields[i]
		if other, twice := called[f.name]; twice {
			panic(fmt.Sprintf("gotail: %s: the fields %s and %s are both stored as %q: give one of them another json tag", t, other, f.Name, f.name))
		}
		called[f.name] = f.Name
		if is := formfield.Base(f.Type); plainTypes[is.String()] != "" && strings.HasPrefix(is.PkgPath(), ours) {
			panic(fmt.Sprintf("gotail: %s: the field %s is a %s, which a template cannot show there: make it a %s", t, f.Name, is, plainTypes[is.String()]))
		}
		formfield.CheckField(t, f.StructField)
		inner := f.in(b)
		if inner == nil {
			continue
		}
		checkInside(inner, above)
		start := reflect.Indirect(v.FieldByIndex(f.Index))
		if f.isIn || !start.IsValid() || start.IsZero() || start.Kind() == reflect.Slice && start.Len() == 0 {
			continue
		}
		if f.refers != "" {
			id := start
			if start.Kind() == reflect.Slice {
				id = start.Index(0)
			}
			panic(fmt.Sprintf("gotail: %s: a new block cannot start with %s %d in the field %s, which may not be there", t, f.refers, id.Uint(), f.Name))
		}
		value, err := f.write(start)
		if err = cmp.Or(err, ValidatePayload(inner, value), formfield.CheckChosen(start)); err != nil {
			panic(fmt.Sprintf("gotail: %s: a new block cannot start with %s in the field %s: %v", t, value, f.Name, err))
		}
	}
}

// LookupBlock returns a copy of the registered block.
func LookupBlock(blockType string) (Block, bool) {
	regMu.RLock()
	b, ok := blockReg[blockType]
	regMu.RUnlock()
	if !ok {
		return nil, false
	}
	return cloneBlock(b), true
}

// RegisteredBlocks returns copies of all of them, by their Type().
func RegisteredBlocks() []Block {
	regMu.RLock()
	defer regMu.RUnlock()
	all := make([]Block, 0, len(blockReg))
	for _, typeID := range slices.Sorted(maps.Keys(blockReg)) {
		all = append(all, cloneBlock(blockReg[typeID]))
	}
	return all
}

// ResetBlocks clears the registry. Intended for tests.
func ResetBlocks() {
	regMu.Lock()
	defer regMu.Unlock()
	blockReg = map[string]Block{}
}

// hiddenIn names a field with the tag nosearch in t, or in a struct inside of it.
func hiddenIn(t reflect.Type, above []reflect.Type) string {
	for t.Kind() == reflect.Pointer || t.Kind() == reflect.Slice || t.Kind() == reflect.Array || t.Kind() == reflect.Map {
		t = t.Elem()
	}
	if t.Kind() != reflect.Struct || slices.Contains(above, t) {
		return ""
	}
	for i := range t.NumField() {
		f := t.Field(i)
		if !formfield.IsInSearch(f) {
			return f.Name
		}
		if inner := hiddenIn(f.Type, append(slices.Clip(above), t)); inner != "" {
			return f.Name + "." + inner
		}
	}
	return ""
}
