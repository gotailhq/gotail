// Package samejson writes equal JSON the same way, which jsonb in PostgreSQL does not keep.
package samejson

import (
	"bytes"
	"encoding/json"
	"strings"
)

var withoutNUL = strings.NewReplacer(`\\`, `\\`, `\u0000`, "")

// Canonical sorts the keys of data. It drops what jsonb refuses: NUL and half an emoji.
func Canonical(data []byte) ([]byte, error) {
	d := json.NewDecoder(bytes.NewReader(data))
	d.UseNumber()
	var v any
	if err := d.Decode(&v); err != nil {
		return nil, err
	}
	out, err := json.Marshal(v)
	if err != nil || !bytes.Contains(out, []byte(`\u0000`)) {
		return out, err
	}
	return []byte(withoutNUL.Replace(string(out))), nil
}
