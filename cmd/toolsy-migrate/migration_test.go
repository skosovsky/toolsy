//go:build linux || darwin

package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/skosovsky/toolsy"
	"github.com/skosovsky/toolsy/adapters/execution/filejournal"
)

const emptyFile = "empty.checkpoint.json"
const rootFile = "root.checkpoint.json"

func encode(t *testing.T, v any) []byte {
	t.Helper()
	b, err := json.Marshal(v)
	require.NoError(t, err)
	return b
}

func fixture(t *testing.T) (migration, plan, *toolsy.Registry, *toolsy.RegistryView) {
	t.Helper()
	dir := t.TempDir()
	source := filepath.Join(dir, "source")
	require.NoError(t, os.Mkdir(source, 0700))
	for _, name := range []string{journal, emptyFile, rootFile, lockName} {
		b, err := os.ReadFile(filepath.Join("testdata", "v0209", name))
		require.NoError(t, err)
		require.NoError(t, os.WriteFile(filepath.Join(source, name), b, 0600))
	}
	src, err := readSource(source)
	require.NoError(t, err)
	m := migration{source: source, syncFile: (*os.File).Sync, validate: func(raw []byte) error {
		if !bytes.Equal(raw, src[journal]) {
			return errors.New("unexpected fixture")
		}
		return nil
	}}
	tool, err := toolsy.NewTool("write", "write", func(context.Context, *toolsy.RunEnv, struct{}) (string, error) {
		t.Fatal("unexpected dispatch")
		return "", nil
	})
	require.NoError(t, err)
	reg, err := toolsy.NewRegistryBuilder().Add(tool).Build()
	require.NoError(t, err)
	root, err := toolsy.NewSession(reg, cursorCodec(t))
	require.NoError(t, err)
	v, err := reg.View(toolsy.RegistryViewSpec{ToolNames: []string{}})
	require.NoError(t, err)
	empty, err := v.NewSession()
	require.NoError(t, err)
	used := 1
	p := plan{Files: src.hashes(), Sessions: map[string]authority{
		emptyFile: {Binding: empty.Binding(), Limit: 2, Used: &used, Decision: "acl-1"},
		rootFile:  {Binding: root.Binding(), Limit: 2, Used: &used, Decision: "acl-2"},
	}, Proofs: map[string]evidence{
		"operation:" + digest([]byte(`["writes","tenant","done"]`)): {Outcome: "completed", Reference: "receipt"},
		"grant:" + digest([]byte("pending")):                        {Outcome: "absent", Reference: "no-dispatch"},
	}}
	return m, p, reg, v
}

func applyPlan(t *testing.T, m *migration, p plan) {
	t.Helper()
	m.apply = true
	m.target = filepath.Join(filepath.Dir(m.source), "new")
	m.planFile = filepath.Join(filepath.Dir(m.source), "plan.json")
	require.NoError(t, os.WriteFile(m.planFile, encode(t, p), 0600))
}

func TestFrozenTransfer(t *testing.T) {
	m, p, reg, v := fixture(t)
	before, err := os.Stat(filepath.Join(m.source, lockName))
	require.NoError(t, err)
	var inventory report
	require.NoError(t, m.run(&inventory))
	require.Equal(t, 1, inventory.Records)
	require.Equal(t, 2, inventory.Grants)
	require.Equal(t, 1, inventory.Consumed)
	entries, err := os.ReadDir(filepath.Dir(m.source))
	require.NoError(t, err)
	require.Len(t, entries, 1)
	applyPlan(t, &m, p)
	var r report

	require.NoError(t, m.run(&r))
	require.Error(t, m.run(&report{}))

	current := filepath.Join(m.target, "current")
	require.True(t, sameLock(before, current))
	require.True(t, sameLock(before, m.source))
	for _, dir := range []string{m.source, filepath.Join(m.target, "archive")} {
		set, e := readSource(dir)
		require.NoError(t, e)
		require.Equal(t, p.Files, set.hashes())
	}
	set, err := readSource(current)
	require.NoError(t, err)
	require.Equal(t, r.Output, set.hashes())
	var cp toolsy.SessionCheckpoint
	require.NoError(t, strict(set[emptyFile], &cp))
	require.Equal(t, []string{}, cp.Binding.View.ToolNames)
	require.Equal(t, cp.Binding, cp.Snapshot.Binding())
	require.Equal(t, v.Snapshot().ID, cp.Binding.View.ID)
	opts := []toolsy.SessionOption{
		toolsy.WithMaxCalls(1),
		toolsy.WithRunPolicy(toolsy.RunPolicy{AllowedTools: []string{"write"}}),
	}
	s, err := v.NewSessionFromCheckpoint(cp, opts...)
	require.NoError(t, err)
	require.Error(
		t,
		s.Execute(
			t.Context(),
			toolsy.ToolCall{ToolName: "write", Input: toolsy.ToolInput{ArgsJSON: []byte("{}"), CallID: "one"}},
			func(toolsy.Chunk) error { return nil },
		),
	)
	require.NoError(t, strict(set[rootFile], &cp))
	ordinary, err := toolsy.NewSessionFromCheckpoint(reg, cp, append(opts, cursorCodec(t))...)
	require.NoError(t, err)
	require.Equal(t, p.Sessions[rootFile].Binding, ordinary.Binding())
	cursor, ok := toolsy.GetSessionState[string](ordinary, "cursor")
	require.True(t, ok)
	require.Equal(t, "preserved", cursor)
	checkExclusions(t, current, set[journal])
}

func checkExclusions(t *testing.T, current string, data []byte) {
	t.Helper()
	var image toolsy.OperationSnapshot
	require.NoError(t, strict(data, &image))
	require.Empty(t, image.Records)
	require.Empty(t, image.Grants)
	require.Empty(t, image.Consumed)
	require.Len(t, image.Retired, 4)
	delete(image.Retired, "grant:spent")
	_, broken := toolsy.RestoreOperationStore(image)
	require.Error(t, broken)
	store, err := filejournal.Open(filepath.Join(current, journal), 0)
	require.NoError(t, err)
	now := time.Now()
	b := toolsy.OperationBinding{
		InputRules:          toolsy.OperationInputRules,
		Namespace:           "writes",
		Scope:               "tenant",
		Subject:             "subject",
		OperationID:         "done",
		Tool:                "write",
		ManifestFingerprint: "manifest",
		PolicyFingerprint:   "new",
		CanonicalDigest:     "new",
		CanonicalRules:      "changed",
	}
	for _, id := range []string{"done", "pending"} {
		b.OperationID = id
		d, e := store.Claim(
			t.Context(),
			toolsy.OperationClaim{Binding: b, AttemptID: "next", Now: now, LeaseUntil: now.Add(time.Minute)},
		)
		require.ErrorContains(t, e, "retired")
		require.False(t, d.Dispatch)
		_, found, e := store.Inspect(t.Context(), b)
		require.ErrorContains(t, e, "retired")
		require.False(t, found)
	}
	b.OperationID = "distinct"
	for _, id := range []string{"spent", "pending"} {
		require.ErrorContains(
			t,
			store.PutGrant(
				t.Context(),
				toolsy.ApprovalGrant{ID: id, Binding: b, Issuer: "host", IssuedAt: now, ExpiresAt: now.Add(time.Hour)},
			),
			"retired",
		)
	}
}

func TestInvalidTransfer(t *testing.T) {
	for _, scenario := range []string{"id", "omitted", "unknown", "limit", "revoked", "unverified", "budget", "locked", "pre-sync", "post-sync", "reader", "changed"} {
		t.Run(scenario, func(t *testing.T) {
			m, p, _, _ := fixture(t)
			switch scenario {
			case "id", "omitted":
				name := filepath.Join(m.source, emptyFile)
				b, e := read(name)
				require.NoError(t, e)
				if scenario == "id" {
					b = bytes.ReplaceAll(b, []byte("b19b756"), []byte("d19b756"))
				} else {
					b = bytes.ReplaceAll(b, []byte(`"tool_names":null,`), nil)
				}
				require.NoError(t, os.WriteFile(name, b, 0600))
				p.Files[emptyFile] = digest(b)
			case "unknown":
				raw, e := read(filepath.Join(m.source, journal))
				require.NoError(t, e)
				raw = bytes.ReplaceAll(raw, []byte("completed"), []byte("unknown_outcome"))
				raw = bytes.ReplaceAll(raw, []byte(`"cmVjZWlwdA=="`), []byte("null"))
				require.NoError(t, os.WriteFile(filepath.Join(m.source, journal), raw, 0600))
				m.validate = func([]byte) error { return nil }
				p.Files[journal] = digest(raw)
			case "limit":
				require.NoError(t, os.Truncate(filepath.Join(m.source, journal), limit+1))
			case "revoked":
				p.Sessions[emptyFile] = p.Sessions[rootFile]
			case "unverified":
				delete(p.Proofs, "grant:"+digest([]byte("pending")))
			case "budget":
				*p.Sessions[emptyFile].Used = 2
			case "locked":
				f, e := os.Open(filepath.Join(m.source, lockName))
				require.NoError(t, e)
				t.Cleanup(func() { require.NoError(t, f.Close()) })
				require.NoError(t, lock(f))
			case "pre-sync", "post-sync":
				m.syncFile = func(f *os.File) error {
					if scenario == "pre-sync" || f.Name() == filepath.Join(filepath.Dir(m.source), "new") {
						return errors.New("sync lost")
					}
					return f.Sync()
				}
			case "reader":
				m.validate = func([]byte) error { return errors.New("invalid history") }
			case "changed":
				p.Files[journal] = "stale"
			}
			applyPlan(t, &m, p)
			before, e := os.ReadFile(filepath.Join(m.source, journal))
			require.NoError(t, e)
			err := m.run(&report{})
			require.Error(t, err)
			after, e := os.ReadFile(filepath.Join(m.source, journal))
			require.NoError(t, e)
			require.Equal(t, before, after)
			if scenario == "post-sync" {
				require.DirExists(t, filepath.Join(m.target, "current"))
			} else {
				require.NoDirExists(t, filepath.Join(m.target, "current"))
			}
		})
	}
}

func cursorCodec(t *testing.T) toolsy.SessionOption {
	t.Helper()
	codecs := toolsy.NewStateCodecRegistry()
	require.NoError(t, toolsy.RegisterJSONCodec[string](codecs, "cursor"))
	return toolsy.WithStateCodecRegistry(codecs)
}

func TestCutoverIdentities(t *testing.T) {
	for _, scenario := range []string{"nested", "missing", "zero", "current"} {
		t.Run(scenario, func(t *testing.T) {
			m, p, _, _ := fixture(t)
			if scenario == "current" {
				path := filepath.Join(m.source, emptyFile)
				raw, e := read(path)
				require.NoError(t, e)
				current, e := convertCheckpoint(raw, nil)
				require.NoError(t, e)
				require.NoError(t, os.WriteFile(path, current, 0600))
				p.Files[emptyFile] = digest(current)
			}
			applyPlan(t, &m, p)
			switch scenario {
			case "nested":
				m.target = filepath.Join(m.source, "result")
			case "missing", "zero":
				view := encode(t, p.Sessions[rootFile].Binding.View)
				field := append(append([]byte(`"view":`), view...), ',')
				var replacement []byte
				if scenario == "zero" {
					replacement = []byte(`"view":{},`)
				}
				raw := bytes.Replace(encode(t, p), field, replacement, 1)
				require.NotEqual(t, encode(t, p), raw)
				require.NoError(t, os.WriteFile(m.planFile, raw, 0600))
			}

			err := m.run(&report{})

			require.Error(t, err)
			require.NoDirExists(t, m.target)
		})
	}
}
