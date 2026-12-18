package toolsy

import (
	"encoding/json"
	"encoding/json/jsontext"
	jsonv2 "encoding/json/v2"
	"math"
	"strconv"
	"testing"

	"github.com/stretchr/testify/require"
)

type v2Price struct{ amount int }

func (p *v2Price) UnmarshalJSONFrom(d *jsontext.Decoder) error {
	return jsonv2.UnmarshalDecode(d, &p.amount)
}

type encodedAmount struct{ amount int }

func (p encodedAmount) MarshalJSONTo(e *jsontext.Encoder) error {
	return e.WriteToken(jsontext.Int(int64(p.amount)))
}

type appendedAmount struct{ amount int }

func (p appendedAmount) AppendText(b []byte) ([]byte, error) {
	return strconv.AppendInt(b, int64(p.amount), 10), nil
}

func TestFinalStreamingCodecs(t *testing.T) {
	// Arrange.
	bound := ValidatedArgs[v2Price]{Raw: []byte("10"), Value: v2Price{amount: 10}}
	// Act.
	same := validateBoundValue(bound)
	bound.Value.amount = 20
	changed := validateBoundValue(bound)
	text := validateBoundValue(ValidatedArgs[appendedAmount]{Raw: []byte("{}"), Value: appendedAmount{amount: 20}})
	output := validateBoundValue(ValidatedArgs[encodedAmount]{Raw: []byte("{}"), Value: encodedAmount{amount: 20}})
	// Assert.
	require.NoError(t, same)
	require.Error(t, changed)
	require.Error(t, text)
	require.Error(t, output)
}

type storedFloat struct{ value float32 }
type storedComplex struct{ value complex64 }

func (f *storedFloat) UnmarshalJSON(raw []byte) error {
	var bits uint32
	if err := json.Unmarshal(raw, &bits); err != nil {
		return err
	}
	f.value = math.Float32frombits(bits)
	return nil
}
func (c *storedComplex) UnmarshalJSON(raw []byte) error {
	var f storedFloat
	if err := json.Unmarshal(raw, &f); err != nil {
		return err
	}
	c.value = complex(0, f.value)
	return nil
}

func TestFinalNaN(t *testing.T) {
	for _, bits := range []uint32{0x7f800001, 0x7fc00001, 0x3f800000} {
		// Arrange.
		raw := []byte(strconv.FormatUint(uint64(bits), 10))
		value := math.Float32frombits(bits)
		// Act.
		scalar := validateBoundValue(ValidatedArgs[storedFloat]{Raw: raw, Value: storedFloat{value: value}})
		pair := validateBoundValue(
			ValidatedArgs[storedComplex]{Raw: raw, Value: storedComplex{value: complex(0, value)}},
		)
		wire := validateBoundValue(ValidatedArgs[uint32]{Raw: raw, Value: bits})
		// Assert.
		require.NoError(t, wire)
		if math.IsNaN(float64(value)) {
			require.Error(t, scalar)
			require.Error(t, pair)
		} else {
			require.NoError(t, scalar)
			require.NoError(t, pair)
		}
	}
}
