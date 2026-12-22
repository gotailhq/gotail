package versioning

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"sort"

	"github.com/gotailhq/gotail/core/streamfield"
)

// Diff statuses used in the diff display.
const (
	DiffAdded     = "added"
	DiffRemoved   = "removed"
	DiffChanged   = "changed"
	DiffReordered = "blocks_reordered"
)

// FieldDiff is one changed field. Old and New are JSON, or "" when absent.
type FieldDiff struct {
	Field  string
	Status string
	Old    string
	New    string
}

// DiffResult aggregates the differences for display.
type DiffResult struct {
	Fields     []FieldDiff
	HasChanges bool
}

func decodeSnapshot(s Snapshot) (map[string]interface{}, error) {
	if len(s) == 0 {
		return nil, fmt.Errorf("versioning: empty snapshot")
	}
	var m map[string]interface{}
	if err := json.Unmarshal(s, &m); err != nil {
		return nil, fmt.Errorf("versioning: decoding snapshot: %w", err)
	}
	return m, nil
}

// canonicalJSON returns a stable JSON encoding for comparison.
func canonicalJSON(v interface{}) (string, error) {
	b, err := json.Marshal(v)
	if err != nil {
		return "", err
	}
	return string(b), nil
}

// DiffRevisions compares two revisions field by field, with rev1ID as the old side.
func (s *Store) DiffRevisions(ctx context.Context, rev1ID, rev2ID uint) ([]FieldDiff, error) {
	rev1, err := s.GetRevision(ctx, rev1ID)
	if err != nil {
		return nil, err
	}
	rev2, err := s.GetRevision(ctx, rev2ID)
	if err != nil {
		return nil, err
	}
	m1, err := decodeSnapshot(rev1.Data)
	if err != nil {
		return nil, err
	}
	m2, err := decodeSnapshot(rev2.Data)
	if err != nil {
		return nil, err
	}
	return diffMaps(m1, m2), nil
}

// CompareWithLive returns what restoring a revision would change in the live object.
func (s *Store) CompareWithLive(ctx context.Context, revisionID uint) (*DiffResult, error) {
	if s.liveReader == nil {
		return nil, fmt.Errorf("versioning: no live reader configured")
	}
	rev, err := s.GetRevision(ctx, revisionID)
	if err != nil {
		return nil, err
	}
	live, err := s.liveReader(ctx, rev.ContentType, rev.ObjectID)
	if err != nil {
		return nil, err
	}
	res := &DiffResult{Fields: diffMaps(live, decodeOrEmpty(rev.Data))}
	res.HasChanges = len(res.Fields) > 0
	return res, nil
}

func decodeOrEmpty(s Snapshot) map[string]interface{} {
	m, _ := decodeSnapshot(s)
	if m == nil {
		return map[string]interface{}{}
	}
	return m
}

func diffMaps(old, new map[string]interface{}) []FieldDiff {
	keys := make(map[string]bool, len(old)+len(new))
	for k := range old {
		keys[k] = true
	}
	for k := range new {
		keys[k] = true
	}
	sorted := make([]string, 0, len(keys))
	for k := range keys {
		sorted = append(sorted, k)
	}
	sort.Strings(sorted)

	var out []FieldDiff
	for _, key := range sorted {
		ov, inOld := old[key]
		nv, inNew := new[key]
		switch {
		case !inNew:
			oldJSON, _ := canonicalJSON(ov)
			out = append(out, FieldDiff{Field: key, Status: DiffRemoved, Old: oldJSON})
		case !inOld:
			newJSON, _ := canonicalJSON(nv)
			out = append(out, FieldDiff{Field: key, Status: DiffAdded, New: newJSON})
		default:
			oldJSON, e1 := canonicalJSON(ov)
			newJSON, e2 := canonicalJSON(nv)
			if e1 != nil || e2 != nil || oldJSON == newJSON {
				continue
			}
			oldItems, oldIsStream := streamItems(ov)
			newItems, newIsStream := streamItems(nv)
			if oldIsStream && newIsStream {
				out = append(out, diffStreamBlocks(key, oldItems, newItems)...)
				continue
			}
			out = append(out, FieldDiff{Field: key, Status: DiffChanged, Old: oldJSON, New: newJSON})
		}
	}
	return out
}

// streamItems returns the blocks of a StreamField value, each in canonical shape.
func streamItems(v interface{}) ([]map[string]interface{}, bool) {
	obj, ok := v.(map[string]interface{})
	if !ok {
		return nil, false
	}
	itemsRaw, ok := obj["items"].([]interface{})
	if !ok {
		return nil, false
	}
	items := make([]map[string]interface{}, 0, len(itemsRaw))
	for _, it := range itemsRaw {
		m, ok := it.(map[string]interface{})
		if !ok {
			return nil, false
		}
		items = append(items, canonicalItem(m))
	}
	return items, true
}

// canonicalItem gives old and new payload shapes the same form, so they compare equal.
func canonicalItem(item map[string]interface{}) map[string]interface{} {
	typeID, _ := item["type"].(string)
	b, ok := streamfield.LookupBlock(typeID)
	if !ok {
		return item
	}
	raw, err := json.Marshal(item["value"])
	if err != nil {
		return item
	}
	flat := streamfield.FlatPayload(b, raw)
	if string(flat) == string(raw) {
		return item
	}
	var value interface{}
	if err := json.Unmarshal(flat, &value); err != nil {
		return item
	}
	canonical := make(map[string]interface{}, len(item))
	for k, v := range item {
		canonical[k] = v
	}
	canonical["value"] = value
	return canonical
}

// diffStreamBlocks reports added and removed blocks, else a changed order as one entry.
func diffStreamBlocks(field string, oldItems, newItems []map[string]interface{}) []FieldDiff {
	oldJSON, newJSON := itemsJSON(oldItems), itemsJSON(newItems)
	var out []FieldDiff
	for _, i := range unmatched(oldJSON, newJSON) {
		out = append(out, FieldDiff{Field: fmt.Sprintf("%s[%d]", field, i), Status: DiffRemoved, Old: oldJSON[i]})
	}
	for _, i := range unmatched(newJSON, oldJSON) {
		out = append(out, FieldDiff{Field: fmt.Sprintf("%s[%d]", field, i), Status: DiffAdded, New: newJSON[i]})
	}
	if len(out) == 0 && !slices.Equal(oldJSON, newJSON) {
		oldAll, _ := canonicalJSON(oldItems)
		newAll, _ := canonicalJSON(newItems)
		out = []FieldDiff{{Field: field, Status: DiffReordered, Old: oldAll, New: newAll}}
	}
	return out
}

func itemsJSON(items []map[string]interface{}) []string {
	out := make([]string, len(items))
	for i, it := range items {
		out[i], _ = canonicalJSON(it)
	}
	return out
}

// unmatched returns the indexes of the items that have no equal partner in others.
func unmatched(items, others []string) []int {
	left := map[string]int{}
	for _, o := range others {
		left[o]++
	}
	var out []int
	for i, it := range items {
		if left[it] > 0 {
			left[it]--
		} else {
			out = append(out, i)
		}
	}
	return out
}
