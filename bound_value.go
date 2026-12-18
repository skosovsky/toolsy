package toolsy

import (
	"bytes"
	"encoding"
	"encoding/json"
	"encoding/json/jsontext"
	jsonv2 "encoding/json/v2"
	"errors"
	"math"
	"reflect"

	"github.com/skosovsky/toolsy/internal/jsonschemax"
)

// Decode within the existing depth, node and duplicate-key limits first.
// The general decoder follows encoding/json v1 for results. An argument
// must never silently replace invalid bytes or a lone surrogate with U+FFFD.
func decodeInputJSON(raw []byte) (any, error) {
	value, err := jsonschemax.Decode(raw)
	if err != nil {
		return nil, err
	}
	if !jsontext.Value(raw).IsValid(jsontext.AllowDuplicateNames(true)) {
		return nil, errors.New("toolsy: invalid Unicode in JSON arguments")
	}
	return value, nil
}

// Check the final representation without invoking the binder or validators again.
// A marshal comparison would collapse absent and explicitly empty omitempty fields.
func validateBoundValue[T any](bound ValidatedArgs[T]) error {
	if _, err := decodeInputJSON(bound.Raw); err != nil {
		return NewValidationError("args binder must provide one valid final JSON value", "args")
	}
	var decoded T
	decoder := json.NewDecoder(bytes.NewReader(bound.Raw))
	decoder.UseNumber()
	if err := decoder.Decode(&decoded); err != nil {
		return wrapArgValidatorError(err)
	}
	if !sameBoundValue(reflect.ValueOf(bound.Value), reflect.ValueOf(decoded), 0, false) {
		return NewValidationError("args binder value disagrees with final JSON", "args")
	}
	return nil
}

// Private proof fields are host-owned. Check every exported field, including
// JSON-ignored fields. Reject unrepresentable graphs instead of guessing.
func sameBoundValue(a, b reflect.Value, depth int, exact bool) bool {
	if !a.IsValid() || !b.IsValid() {
		return a.IsValid() == b.IsValid()
	}
	if a.Type() != b.Type() || depth > 512 {
		return false
	}
	// Codec-backed values can store the entire public representation in
	// private fields. Compare it recursively, including the sign of zero.
	exact = exact || hasInputCodec(a.Type())
	switch a.Kind() {
	case reflect.Interface, reflect.Pointer:
		return sameBoundValue(a.Elem(), b.Elem(), depth+1, exact)
	case reflect.Struct:
		return sameBoundFields(a, b, depth, exact)
	case reflect.Map:
		return sameBoundMap(a, b, depth, exact)
	case reflect.Slice:
		if a.IsNil() != b.IsNil() {
			return false
		}
		fallthrough
	case reflect.Array:
		if a.Len() != b.Len() {
			return false
		}
		for i := range a.Len() {
			if !sameBoundValue(a.Index(i), b.Index(i), depth+1, exact) {
				return false
			}
		}
		return true
	case reflect.Float32, reflect.Float64:
		// Reject NaN before comparing bits. Float and Complex widen 32-bit
		// components and can silently turn a signaling NaN into a quiet one.
		return a.Equal(b) && math.Float64bits(a.Float()) == math.Float64bits(b.Float())
	case reflect.Complex64, reflect.Complex128:
		x, y := a.Complex(), b.Complex()
		return a.Equal(b) && math.Float64bits(real(x)) == math.Float64bits(real(y)) &&
			math.Float64bits(imag(x)) == math.Float64bits(imag(y))
	case reflect.Func:
		return a.IsNil() && b.IsNil()
	case reflect.Invalid, reflect.Bool, reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64,
		reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64, reflect.Uintptr,
		reflect.Chan, reflect.String, reflect.UnsafePointer:
		return a.Equal(b)
	default:
		return false
	}
}

func sameBoundFields(a, b reflect.Value, depth int, exact bool) bool {
	for i := range a.NumField() {
		f := a.Type().Field(i)
		if (exact || f.IsExported() || f.Anonymous) && !sameBoundValue(a.Field(i), b.Field(i), depth+1, exact) {
			return false
		}
	}
	return true
}

func hasInputCodec(t reflect.Type) bool {
	ptr := reflect.PointerTo(t)
	return ptr.Implements(reflect.TypeFor[jsonv2.UnmarshalerFrom]()) ||
		ptr.Implements(reflect.TypeFor[jsonv2.MarshalerTo]()) ||
		ptr.Implements(reflect.TypeFor[encoding.TextAppender]()) ||
		ptr.Implements(reflect.TypeFor[json.Unmarshaler]()) ||
		ptr.Implements(reflect.TypeFor[encoding.TextUnmarshaler]()) ||
		ptr.Implements(reflect.TypeFor[json.Marshaler]()) ||
		ptr.Implements(reflect.TypeFor[encoding.TextMarshaler]())
}

func sameBoundMap(a, b reflect.Value, depth int, exact bool) bool {
	if a.IsNil() != b.IsNil() || a.Len() != b.Len() {
		return false
	}
	// MapIndex alone cannot distinguish +0 from -0. For composite or
	// floating-point keys, compare the actual stored keys as well. String
	// and integer keys already have exact equality.
	var keys map[any]reflect.Value
	if !exactLookupKey(a.Type().Key().Kind()) {
		keys = make(map[any]reflect.Value, b.Len())
		entries := b.MapRange()
		for entries.Next() {
			k := entries.Key()
			if !k.CanInterface() {
				return false
			}
			keys[k.Interface()] = k
		}
	}
	entries := a.MapRange()
	for entries.Next() {
		k := entries.Key()
		if keys != nil && (!k.CanInterface() || !sameBoundValue(k, keys[k.Interface()], depth+1, true)) {
			return false
		}
		if !sameBoundValue(entries.Value(), b.MapIndex(k), depth+1, exact) {
			return false
		}
	}
	return true
}

func exactLookupKey(k reflect.Kind) bool {
	return k == reflect.String || k == reflect.Bool || k >= reflect.Int && k <= reflect.Uintptr
}
