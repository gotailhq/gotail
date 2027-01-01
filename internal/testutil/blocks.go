package testutil

import (
	"database/sql/driver"
	"encoding/json"

	"gotail.org/core/streamfield"
)

type items struct {
	Items []streamfield.TypedBlock `json:"items"`
}

// Blocks reads some blocks as the database has them.
func Blocks[T streamfield.BlockList](stored ...streamfield.TypedBlock) (s streamfield.Schema[T]) {
	raw, err := json.Marshal(items{stored})
	if err == nil {
		err = s.Scan(raw)
	}
	if err != nil {
		panic(err)
	}
	return s
}

// ItemsOf is how the database gets the blocks of a streamfield.Schema.
func ItemsOf(s driver.Valuer) []streamfield.TypedBlock {
	raw, err := s.Value()
	if err != nil {
		panic(err)
	}
	var stored items
	if err := json.Unmarshal([]byte(raw.(string)), &stored); err != nil {
		panic(err)
	}
	return stored.Items
}
