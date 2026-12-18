package main

import (
	"bytes"
	"encoding/json"
	"encoding/json/jsontext"
	jsonv2 "encoding/json/v2"
	"errors"
	"reflect"
	"strings"

	"github.com/skosovsky/toolsy"
)

type oldView toolsy.RegistryViewSnapshot
type oldBinding struct {
	View     oldView  `json:"view"`
	Names    []string `json:"tool_names"`
	Manifest string   `json:"manifest_digest"`
	Policy   string   `json:"policy_digest,omitempty"`
	Schema   string   `json:"state_schema_digest,omitempty"`
}

type checkpoint struct {
	Binding  json.RawMessage `json:"binding"`
	Snapshot struct {
		Version int             `json:"version"`
		Payload json.RawMessage `json:"payload"`
		Binding json.RawMessage `json:"binding"`
	} `json:"snapshot"`
}

type authority struct {
	Binding  toolsy.SessionBinding `json:"binding"`
	Decision string                `json:"decision"`
	Limit    int                   `json:"limit"`
	Used     *int                  `json:"used"`
}

func strict(raw []byte, dst any) error {
	return jsonv2.Unmarshal(raw, dst, jsonv2.RejectUnknownMembers(true))
}

// Compare the complete emitted shape, including explicit nulls. In particular,
// a missing view or list cannot be inferred from a zero Go value.
func decodeBinding(raw []byte) (oldBinding, error) {
	var b oldBinding
	if err := strict(raw, &b); err != nil {
		return b, err
	}

	encoded, err := json.Marshal(b)
	if err != nil {
		return b, err
	}
	if !sameShape(raw, encoded) || b.Manifest == "" || emptyArray(b.Names) || emptyArray(b.View.ToolNames) ||
		emptyArray(b.View.RequiredToolNames) {
		return b, errors.New("ambiguous binding")
	}
	return b, nil
}

func viewID(v oldView) (string, error) {
	v.ID = ""
	raw, err := json.Marshal(v)
	return digest(raw), err
}

func (b oldBinding) upgradeView(v *oldView) error {
	if v.ID == "" {
		var root oldView
		if !reflect.DeepEqual(*v, root) {
			return errors.New("ambiguous root")
		}
		return nil
	}
	id, err := viewID(*v)
	if err != nil || id != v.ID || v.ManifestDigest != b.Manifest || !reflect.DeepEqual(v.ToolNames, b.Names) {
		return errors.New("invalid view identity")
	}
	if len(v.ToolNames) > 0 {
		return nil
	}
	if v.ManifestDigest != digest(nil) || len(v.RequiredToolNames) > 0 {
		return errors.New("invalid empty view")
	}
	v.ToolNames = []string{}
	v.ID, err = viewID(*v)
	return err
}

func (b oldBinding) upgrade() (toolsy.SessionBinding, error) {
	v := b.View
	if err := b.upgradeView(&v); err != nil {
		return toolsy.SessionBinding{}, err
	}
	if len(b.Names) == 0 {
		b.Names = []string{}
	}
	return toolsy.SessionBinding{
		View:              toolsy.RegistryViewSnapshot(v),
		ToolNames:         b.Names,
		ManifestDigest:    b.Manifest,
		PolicyDigest:      b.Policy,
		StateSchemaDigest: b.Schema,
	}, nil
}

func convertCheckpoint(raw []byte, a *authority) ([]byte, error) {
	var cp checkpoint
	if err := strict(raw, &cp); err != nil {
		return nil, err
	}
	if cp.Snapshot.Version != 1 || len(cp.Snapshot.Payload) == 0 || cp.Snapshot.Payload[0] != '{' {
		return nil, errors.New("invalid state envelope")
	}
	outer, err := decodeBinding(cp.Binding)
	if err != nil {
		return nil, err
	}
	inner, err := decodeBinding(cp.Snapshot.Binding)
	if err != nil || !reflect.DeepEqual(inner, outer) {
		return nil, errors.New("inconsistent checkpoint")
	}
	binding, err := outer.upgrade()
	if err != nil {
		return nil, err
	}
	if a != nil &&
		(a.Used == nil || *a.Used < 0 || a.Limit <= *a.Used || strings.TrimSpace(a.Decision) == "" || !reflect.DeepEqual(binding, a.Binding)) {
		return nil, errors.New("authority or budget mismatch")
	}
	cp.Binding, err = json.Marshal(binding)
	if err != nil {
		return nil, err
	}
	cp.Snapshot.Binding = cp.Binding
	data, err := json.Marshal(cp)
	if err != nil {
		return nil, err
	}
	var current toolsy.SessionCheckpoint
	if err = strict(data, &current); err != nil {
		return nil, err
	}
	return data, nil
}

func emptyArray(names []string) bool { return names != nil && len(names) == 0 }

func sameShape(raw, encoded []byte) bool {
	original := jsontext.Value(bytes.Clone(raw))
	canonical := jsontext.Value(encoded)
	return original.Canonicalize() == nil && canonical.Canonicalize() == nil && bytes.Equal(original, canonical)
}
