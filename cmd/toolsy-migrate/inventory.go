package main

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"strings"

	"github.com/skosovsky/toolsy"
)

const journal = "operations.json"
const lockName = journal + ".lock"
const limit = 8 << 20

func digest(b []byte) string {
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}

type history struct {
	Records  map[string]toolsy.OperationRecord `json:"records"`
	Grants   map[string]toolsy.ApprovalGrant   `json:"grants"`
	Consumed map[string]string                 `json:"consumed"`
}
type evidence struct {
	Outcome   string `json:"outcome"`
	Reference string `json:"reference"`
}
type plan struct {
	Files    map[string]string    `json:"files"`
	Sessions map[string]authority `json:"sessions"`
	Proofs   map[string]evidence  `json:"proofs"`
}
type link struct {
	State       string `json:"state"`
	Grant       string `json:"grant,omitempty"`
	Attempts    int    `json:"attempts"`
	ResultBytes int    `json:"result_bytes"`
	ResultSHA   string `json:"result_sha256"`
}
type report struct {
	Files    map[string]string `json:"files"`
	Sizes    map[string]int    `json:"sizes"`
	Records  int               `json:"records"`
	Grants   int               `json:"grants"`
	Consumed int               `json:"consumed"`
	Links    map[string]link   `json:"links"`
	Unused   map[string]string `json:"unused"`
	Output   map[string]string `json:"output,omitempty"`
	PlanSHA  string            `json:"plan_sha256,omitempty"`
}

func inspectHistory(raw []byte, r *report) (toolsy.OperationSnapshot, error) {
	var h history
	next := toolsy.NewMemoryOperationStore().Snapshot()
	if err := strict(raw, &h); err != nil {
		return next, err
	}
	r.Records, r.Grants, r.Consumed = len(h.Records), len(h.Grants), len(h.Consumed)
	r.Links = make(map[string]link)
	r.Unused = make(map[string]string)
	sha := digest(raw)
	for key, record := range h.Records {
		item := link{Grant: "",
			State:       string(record.State),
			Attempts:    len(record.Attempts),
			ResultBytes: len(record.Result),
			ResultSHA:   digest(record.Result),
		}
		if record.GrantID != "" {
			item.Grant = digest([]byte(record.GrantID))
		}
		r.Links[digest([]byte(key))] = item
		next.Retired["operation:"+key] = sha
	}
	for id, g := range h.Grants {
		b := g.Binding
		key, err := json.Marshal([3]string{b.Namespace, b.Scope, b.OperationID})
		if err != nil {
			return next, err
		}
		next.Retired["operation:"+string(key)] = sha
		next.Retired["grant:"+id] = sha
		if _, ok := h.Consumed[id]; !ok {
			r.Unused[digest([]byte(id))] = digest(key)
		}
	}
	encoded, err := json.Marshal(next.Retired)
	next.RetiredSHA256 = digest(encoded)
	return next, err
}

func (r report) verifyProofs(raw []byte, p plan) error {
	if len(p.Proofs) != len(r.Links)+len(r.Unused) {
		return errors.New("incomplete evidence")
	}
	for hash, l := range r.Links {
		proof := p.Proofs["operation:"+hash]
		if (l.State != "completed" && l.State != "rejected") || proof.Outcome != l.State ||
			strings.TrimSpace(proof.Reference) == "" {
			return errors.New("unresolved action")
		}
	}
	var h history
	if err := strict(raw, &h); err != nil {
		return err
	}
	for id, g := range h.Grants {
		if _, ok := h.Consumed[id]; ok {
			continue
		}
		proof := p.Proofs["grant:"+digest([]byte(id))]
		if strings.TrimSpace(proof.Reference) == "" ||
			(proof.Outcome != "absent" && (proof.Outcome != "idempotent" || strings.TrimSpace(g.Binding.DownstreamKey) == "")) {
			return errors.New("unresolved approval")
		}
	}
	return nil
}
