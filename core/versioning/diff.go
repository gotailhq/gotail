package versioning

import (
	"context"
	"encoding/json"
	"fmt"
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

// FieldDiff is one field-level difference between two snapshots. Old/New are
// JSON-encoded values ("" when absent).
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

// decodeSnapshot parses a snapshot into a JSON object map.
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

// DiffRevisions computes the field-level diff between two revisions
// (rev1 = old, rev2 = new). StreamField values (wire format {"items":[...]})
// are compared block-by-block so added/removed/reordered blocks are visible.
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

// CompareWithLive diffs a revision against the current live object (what
// would change if the revision were published).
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

// diffMaps compares two JSON object maps field by field, in sorted field
// order so the output is deterministic.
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
			// StreamField wire format: compare block by block.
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

// streamItems extracts the block list from a StreamField wire value, with every
// payload in its canonical shape: a revision written before single-value blocks
// were stored bare then compares equal to the same content written after.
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

// canonicalItem returns one stream item with its payload in canonical shape. A
// block type that is not registered is left as it is.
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

// diffStreamBlocks compares two block lists: added/removed blocks are
// reported individually; identical multisets in different order yield a
// single reordering entry.
func diffStreamBlocks(field string, oldItems, newItems []map[string]interface{}) []FieldDiff {
	var out []FieldDiff
	oldKeys := make(map[string]int)
	for i, it := range oldItems {
		k, _ := canonicalJSON(it)
		oldKeys[k] = i
	}
	newKeys := make(map[string]int)
	for i, it := range newItems {
		k, _ := canonicalJSON(it)
		newKeys[k] = i
	}

	addedIdx := make([]int, 0)
	for k, i := range newKeys {
		if _, ok := oldKeys[k]; !ok {
			addedIdx = append(addedIdx, i)
		}
	}
	sort.Ints(addedIdx)
	removedIdx := make([]int, 0)
	for k, i := range oldKeys {
		if _, ok := newKeys[k]; !ok {
			removedIdx = append(removedIdx, i)
		}
	}
	sort.Ints(removedIdx)

	var added, removed []FieldDiff
	for _, i := range addedIdx {
		outJSON, _ := canonicalJSON(newItems[i])
		added = append(added, FieldDiff{Field: fmt.Sprintf("%s[%d]", field, i), Status: DiffAdded, New: outJSON})
	}
	for _, i := range removedIdx {
		outJSON, _ := canonicalJSON(oldItems[i])
		removed = append(removed, FieldDiff{Field: fmt.Sprintf("%s[%d]", field, i), Status: DiffRemoved, Old: outJSON})
	}
	if len(added) > 0 || len(removed) > 0 {
		out = append(out, removed...)
		out = append(out, added...)
		return out
	}
	// Same multiset: check ordering.
	for i := range oldItems {
		okJSON, _ := canonicalJSON(oldItems[i])
		nwJSON, _ := canonicalJSON(newItems[i])
		if okJSON != nwJSON {
			oldAll, _ := canonicalJSON(oldItems)
			newAll, _ := canonicalJSON(newItems)
			return []FieldDiff{{Field: field, Status: DiffReordered, Old: oldAll, New: newAll}}
		}
	}
	return nil
}
