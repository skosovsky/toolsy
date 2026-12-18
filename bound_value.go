package toolsy

import (
	"bytes"
	"encoding"
	"encoding/json"
	"math"
	"reflect"

	"github.com/skosovsky/toolsy/internal/jsonschemax"
)

// Check the final representation without invoking the binder or validators again.
// A marshal comparison would collapse absent and explicitly empty omitempty fields.
func validateBoundValue[T any](bound ValidatedArgs[T]) error {
	if _, err := jsonschemax.Decode(bound.Raw); err != nil {
		return NewValidationError("args binder must provide one valid final JSON value", "args")
	}
	var decoded T
	decoder := json.NewDecoder(bytes.NewReader(bound.Raw))
	decoder.UseNumber()
	if err := decoder.Decode(&decoded); err != nil {
		return wrapArgValidatorError(err)
	}
	if !sameBoundValue(reflect.ValueOf(bound.Value), reflect.ValueOf(decoded), 0) {
		return NewValidationError("args binder value disagrees with final JSON", "args")
	}
	return nil
}

// Private proof fields are host-owned. Check every exported field, including
// JSON-ignored fields. Reject unrepresentable graphs instead of guessing.
func sameBoundValue(a, b reflect.Value, depth int) bool {
	if !a.IsValid() || !b.IsValid() {
		return a.IsValid() == b.IsValid()
	}
	if a.Type() != b.Type() || depth > 512 {
		return false
	}
	switch a.Kind() {
	case reflect.Interface, reflect.Pointer:
		return sameBoundValue(a.Elem(), b.Elem(), depth+1)
	case reflect.Struct:
		return sameBoundFields(a, b, depth)
	case reflect.Map:
		return sameBoundMap(a, b, depth)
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
			if !sameBoundValue(a.Index(i), b.Index(i), depth+1) {
				return false
			}
		}
		return true
	case reflect.Float32, reflect.Float64:
		return math.Float64bits(a.Float()) == math.Float64bits(b.Float())
	case reflect.Invalid, reflect.Bool, reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64,
		reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64, reflect.Uintptr,
		reflect.Complex64, reflect.Complex128, reflect.Chan, reflect.Func, reflect.String, reflect.UnsafePointer:
		return reflect.DeepEqual(a.Interface(), b.Interface())
	default:
		return false
	}
}

func sameBoundFields(a, b reflect.Value, depth int) bool {
	// A public field with a custom codec may store its entire public
	// representation privately (for example time.Time).
	if hasInputCodec(a.Type()) && a.CanInterface() && !reflect.DeepEqual(a.Interface(), b.Interface()) {
		return false
	}
	for i := range a.NumField() {
		f := a.Type().Field(i)
		if (f.IsExported() || f.Anonymous) && !sameBoundValue(a.Field(i), b.Field(i), depth+1) {
			return false
		}
	}
	return true
}

func hasInputCodec(t reflect.Type) bool {
	ptr := reflect.PointerTo(t)
	return ptr.Implements(reflect.TypeFor[json.Unmarshaler]()) ||
		ptr.Implements(reflect.TypeFor[encoding.TextUnmarshaler]()) ||
		ptr.Implements(reflect.TypeFor[json.Marshaler]()) ||
		ptr.Implements(reflect.TypeFor[encoding.TextMarshaler]())
}

// Reflection cannot replace an unexported embedded pointer with its clone.
// Reject that DTO shape before validation can mutate its promoted fields.
func unsafeInputEmbedding(t reflect.Type, seen map[reflect.Type]bool) bool {
	if seen[t] {
		return false
	}
	seen[t] = true
	if t.Kind() == reflect.Pointer || t.Kind() == reflect.Map || t.Kind() == reflect.Array ||
		t.Kind() == reflect.Slice {
		return unsafeInputEmbedding(t.Elem(), seen)
	}
	if t.Kind() != reflect.Struct {
		return false
	}
	for f := range t.Fields() {
		if !f.IsExported() && f.Anonymous && f.Type.Kind() != reflect.Struct {
			return true
		}
		if (f.IsExported() || f.Anonymous) && unsafeInputEmbedding(f.Type, seen) {
			return true
		}
	}
	return false
}

func sameBoundMap(a, b reflect.Value, depth int) bool {
	if a.IsNil() != b.IsNil() || a.Len() != b.Len() {
		return false
	}
	entries := a.MapRange()
	for entries.Next() {
		if !sameBoundValue(entries.Value(), b.MapIndex(entries.Key()), depth+1) {
			return false
		}
	}
	return true
}
