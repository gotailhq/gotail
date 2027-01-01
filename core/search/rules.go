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

// rulesOfProject has a number for each type, which is another one when other fields of it have the tag nosearch than before, or it has a
// String method now, and 0 without both. By that the index notices that it was made of something else. "" is about all types together.
func rulesOfProject() map[string]int64 {
	rules := map[string]int64{}
	var all []string
	note := func(key string, model any, more ...string) {
		t := reflect.Indirect(reflect.ValueOf(model)).Type()
		own := append(hiddenIn(t, t.String(), nil), more...)
		rules[key], all = sumOf(own), append(all, own...)
	}
	for _, name := range page.AllPageTypes() {
		if p, ok := page.LookupPageType(name); ok {
			note(name, p)
		}
	}
	for _, reg := range snippet.AllSnippets() {
		var more []string
		if reg.HasName() {
			more = append(more, reg.Proto.TableName()+" has names")
		}
		note(SnippetKey(reg.Proto.TableName()), reg.New(), more...)
	}
	for _, reg := range setting.AllSettings() {
		note(SettingKey(reg.Proto.TableName()), reg.New())
	}
	note(MediaImageKey, media.NewImage())
	note(MediaDocumentKey, media.NewDocument())
	rules[""] = sumOf(all)
	return rules
}

func sumOf(all []string) int64 {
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
