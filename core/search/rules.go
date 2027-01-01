package search

import (
	"hash/fnv"
	"reflect"
	"slices"
	"strings"

	"gotail.org/core/media"
	"gotail.org/core/page"
	"gotail.org/core/setting"
	"gotail.org/core/snippet"
	"gotail.org/core/streamfield"
	"gotail.org/internal/formfield"
)

// rulesOfProject is another number when other fields have the tag nosearch than before, or other snippets a String method, and 0 when there
// is none of both. By that the index notices that it was made of something else.
func rulesOfProject() int64 {
	var all []string
	note := func(model any) {
		t := reflect.Indirect(reflect.ValueOf(model)).Type()
		all = append(all, hiddenIn(t, t.String(), nil)...)
	}
	for _, name := range page.AllPageTypes() {
		if p, ok := page.LookupPageType(name); ok {
			note(p)
		}
	}
	for _, reg := range snippet.AllSnippets() {
		note(reg.New())
		if reg.HasName() {
			all = append(all, reg.Proto.TableName()+" has names")
		}
	}
	for _, reg := range setting.AllSettings() {
		note(reg.New())
	}
	note(media.NewImage())
	note(media.NewDocument())
	if len(all) == 0 {
		return 0
	}
	slices.Sort(all)
	sum := fnv.New64a()
	_, _ = sum.Write([]byte(strings.Join(slices.Compact(all), "\n")))
	return int64(sum.Sum64())
}

type blockList interface{ AllowedBlocks() []streamfield.Block }

func hiddenInBlocks(list blockList, at string, above []reflect.Type, depth int) (all []string) {
	for _, b := range list.AllowedBlocks() {
		name := at + "." + b.Type()
		if inner, ok := b.(blockList); ok && depth < 8 { // a list that a function has made knows its blocks only itself
			all = append(all, hiddenInBlocks(inner, name, above, depth+1)...)
		} else {
			all = append(all, hiddenIn(reflect.TypeOf(b), name, above)...)
		}
	}
	return all
}

// hiddenIn names the hidden fields of a type, and of the blocks that it can have.
func hiddenIn(t reflect.Type, at string, above []reflect.Type) (all []string) {
	for slices.Contains([]reflect.Kind{reflect.Pointer, reflect.Slice, reflect.Array, reflect.Map}, t.Kind()) {
		t = t.Elem()
	}
	if t.Kind() != reflect.Struct || slices.Contains(above, t) {
		return nil
	}
	above = append(slices.Clip(above), t)
	if list, ok := reflect.New(t).Interface().(blockList); ok {
		return hiddenInBlocks(list, at, above, 0)
	}
	for i := range t.NumField() {
		f := t.Field(i)
		if !f.IsExported() && !f.Anonymous { // a block may embed a struct with a small letter
			continue
		}
		if name := at + "." + f.Name; !formfield.IsInSearch(f) {
			all = append(all, name)
		} else {
			all = append(all, hiddenIn(f.Type, name, above)...)
		}
	}
	return all
}
