package versioning

import (
	"bytes"
	"cmp"
	"encoding/json"
	"fmt"
	"regexp"
	"slices"
	"strings"

	"gotail.org/core/streamfield"
	"gotail.org/internal/samejson"
)

// The statuses of a difference.
const (
	DiffAdded     = "added"
	DiffRemoved   = "removed"
	DiffChanged   = "changed"
	DiffReordered = "reordered" // the blocks of a StreamField are in another order
)

// FieldDiff is one changed field, or one changed block of a StreamField: Block is then the
// type of the block that Old and New hold the value of.
type FieldDiff struct {
	Field  string
	Block  string
	Status string
	Old    any
	New    any
}

// Content decodes the stored object.
func (r Revision) Content() (map[string]any, error) {
	var m map[string]any
	if err := samejson.Decode(r.Data, &m); err != nil {
		return nil, fmt.Errorf("versioning: decoding revision %d: %w", r.ID, err)
	}
	return m, nil
}

// Diff compares two contents field by field, by name.
func Diff(old, new map[string]any) []FieldDiff {
	names := make([]string, 0, len(old)+len(new))
	for name := range old {
		names = append(names, name)
	}
	for name := range new {
		names = append(names, name)
	}
	slices.Sort(names)

	var out []FieldDiff
	for _, name := range slices.Compact(names) {
		was, inOld := old[name]
		is, inNew := new[name]
		oldBlocks, wasStream := streamBlocks(was)
		newBlocks, isStream := streamBlocks(is)
		switch {
		case !inNew:
			out = append(out, FieldDiff{Field: name, Status: DiffRemoved, Old: was})
		case !inOld:
			out = append(out, FieldDiff{Field: name, Status: DiffAdded, New: is})
		case wasStream && isStream:
			out = append(out, diffBlocks(name, oldBlocks, newBlocks)...)
		case !bytes.Equal(asJSON(was), asJSON(is)):
			out = append(out, FieldDiff{Field: name, Status: DiffChanged, Old: was, New: is})
		}
	}
	return out
}

func asJSON(v any) []byte {
	b, _ := json.Marshal(v)
	return b
}

type block struct {
	typ   string
	value any
	json  string
	words map[string]int
	size  int // how many words
}

// streamBlocks returns the blocks of a StreamField value.
func streamBlocks(v any) ([]block, bool) {
	obj, ok := v.(map[string]any)
	if !ok {
		return nil, false
	}
	items, ok := obj["items"].([]any)
	if !ok {
		return nil, false
	}
	blocks := make([]block, len(items))
	for i, it := range items {
		item, ok := it.(map[string]any)
		if !ok {
			return nil, false
		}
		b := &blocks[i]
		b.typ, _ = item["type"].(string)
		b.value = canonicalValue(b.typ, item["value"])
		b.json = b.typ + string(asJSON(b.value))
	}
	return blocks, true
}

// canonicalValue gives both stored shapes of a value the same form, so they compare equal.
func canonicalValue(typ string, value any) any {
	b, ok := streamfield.LookupBlock(typ)
	if !ok {
		return value
	}
	var flat any
	if samejson.Decode(streamfield.FlatPayload(b, asJSON(value)), &flat) != nil {
		return value
	}
	return flat
}

// diffBlocks finds the old version of every block: the equal one, the one that shares the
// most words, or the one in the same place.
func diffBlocks(field string, old, new []block) []FieldDiff {
	partner := make([]int, len(old)) // the index in new, or -1
	taken := make([]bool, len(new))
	pair := func(i, j int) { partner[i], taken[j] = j, true }
	for i := range partner {
		partner[i] = -1
	}
	// What is the same at the beginning and at the end stays there, or one of two equal dividers would seem to have moved.
	short, first, last := min(len(old), len(new)), 0, 0
	for first < short && old[first].json == new[first].json {
		pair(first, first)
		first++
	}
	for last < short-first && old[len(old)-1-last].json == new[len(new)-1-last].json {
		last++
		pair(len(old)-last, len(new)-last)
	}
	equal := map[string][]int{}
	for j, b := range new {
		if !taken[j] {
			equal[b.json] = append(equal[b.json], j)
		}
	}
	var lost []int
	for i, b := range old {
		if partner[i] >= 0 {
			continue
		}
		if at := equal[b.json]; len(at) > 0 {
			pair(i, at[0])
			equal[b.json] = at[1:]
		} else {
			lost = append(lost, i)
		}
	}
	for _, m := range likely(old, new, lost, taken) {
		if partner[m.i] < 0 && !taken[m.j] {
			pair(m.i, m.j)
		}
	}
	for _, i := range lost {
		next := 0
		if i > 0 {
			next = partner[i-1] + 1
		}
		if partner[i] < 0 && (i == 0 || next > 0) && next < len(new) && !taken[next] && old[i].typ == new[next].typ {
			pair(i, next)
		}
	}

	was := make([]int, len(new)) // the reverse of partner
	for j := range was {
		was[j] = -1
	}
	removed := map[int][]FieldDiff{} // by the block of new that comes before
	before, reordered := -1, false
	for i, j := range partner {
		if j < 0 {
			removed[before] = append(removed[before], FieldDiff{Field: field, Block: old[i].typ, Status: DiffRemoved, Old: old[i].value})
			continue
		}
		was[j] = i
		reordered = reordered || j < before
		before = max(before, j)
	}
	out := removed[-1]
	for j, b := range new {
		if i := was[j]; i < 0 {
			out = append(out, FieldDiff{Field: field, Block: b.typ, Status: DiffAdded, New: b.value})
		} else if old[i].json != b.json {
			out = append(out, FieldDiff{Field: field, Block: b.typ, Status: DiffChanged, Old: old[i].value, New: b.value})
		}
		out = append(out, removed[j]...)
	}
	if reordered {
		out = append(out, FieldDiff{Field: field, Status: DiffReordered})
	}
	return out
}

type match struct {
	i, j  int
	alike float64
}

// likely pairs the lost blocks with new ones of their type that share at least a third of
// the words, the most alike first.
func likely(old, new []block, lost []int, taken []bool) []match {
	var matches []match
	if len(lost)*len(new) > 100_000 {
		return nil // too many to compare
	}
	for _, i := range lost {
		for j := range new {
			if taken[j] || old[i].typ != new[j].typ {
				continue
			}
			if alike := likeness(&old[i], &new[j]); alike > 0.33 {
				matches = append(matches, match{i, j, alike})
			}
		}
	}
	slices.SortStableFunc(matches, func(a, b match) int { return cmp.Compare(b.alike, a.alike) })
	return matches
}

func likeness(a, b *block) float64 {
	for _, x := range []*block{a, b} {
		if x.words == nil {
			x.words = map[string]int{}
			x.count(x.value)
		}
	}
	shared := 0
	for word, n := range a.words {
		shared += min(n, b.words[word])
	}
	return 2 * float64(shared) / float64(max(1, a.size+b.size))
}

var tag = regexp.MustCompile(`<[^>]*>`)

func (b *block) count(value any) {
	switch v := value.(type) {
	case string:
		for word := range strings.FieldsSeq(tag.ReplaceAllString(v, " ")) {
			b.words[word]++
			b.size++
		}
	case []any:
		for _, inner := range v {
			b.count(inner)
		}
	case map[string]any:
		for _, inner := range v {
			b.count(inner)
		}
	}
}
