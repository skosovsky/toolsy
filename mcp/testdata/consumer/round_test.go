package consumer_test

import (
	"encoding/json"
	"errors"
	"testing"

	"github.com/skosovsky/toolsy/mcp"
)

func TestSavedRound(t *testing.T) {
	var record struct {
		Round mcp.Round `json:"round"`
	}
	record.Round.RequestState = "old"

	err := json.Unmarshal(
		[]byte(`{"round":{"inputResponses":{"id":{"action":"accept","content":{"n":9007199254740993}}}}}`),
		&record,
	)

	if !errors.Is(err, mcp.ErrUnsupported) || record.Round.RequestState != "old" {
		t.Fatalf("lossy load: %v", err)
	}
}
