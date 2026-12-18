package jsonschemax

import (
	"encoding/json/jsontext"
	"errors"
)

// DecodeInput validates arguments within the existing depth, node and duplicate-key limits first.
// The general decoder follows encoding/json v1 for results. An argument
// must never silently replace invalid bytes or a lone surrogate with U+FFFD.
func DecodeInput(raw []byte) (any, error) {
	value, err := Decode(raw)
	if err != nil {
		return nil, err
	}
	if !jsontext.Value(raw).IsValid(jsontext.AllowDuplicateNames(true)) {
		return nil, errors.New("toolsy: invalid Unicode in JSON arguments")
	}
	return value, nil
}
