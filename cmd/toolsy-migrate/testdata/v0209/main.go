// A separate executable built exclusively with the published v0.20.9 module.
package main

import (
	"crypto/sha256"
	"encoding/json/v2"
	"fmt"
	"io"
	"os"

	"github.com/skosovsky/toolsy"
)

func main() {
	const limit = 8 << 20
	raw, err := io.ReadAll(io.LimitReader(os.Stdin, limit+1))
	var snapshot toolsy.OperationSnapshot
	if err != nil || len(raw) > limit || json.Unmarshal(raw, &snapshot, json.RejectUnknownMembers(true)) != nil {
		os.Exit(1)
	}
	if _, err = toolsy.RestoreOperationStore(snapshot); err != nil {
		os.Exit(1)
	}
	fmt.Printf("%x", sha256.Sum256(raw))
}
