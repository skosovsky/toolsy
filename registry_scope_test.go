package toolsy

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"iter"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/require"
)

type scopedExecutor interface {
	ToolNames() []string
	ManifestSet() (ManifestSet, error)
	Execute(context.Context, ToolCall, func(Chunk) error) error
	ExecuteIter(context.Context, ToolCall) iter.Seq2[Chunk, error]
	ExecuteBatchStream(context.Context, []ToolCall, func(Chunk) error) error
}

func payRegistry(t *testing.T) (*Registry, *atomic.Int32) {
	t.Helper()
	effects := new(atomic.Int32)
	pay, err := NewTool("pay", "record", func(context.Context, *RunEnv, struct{}) (string, error) {
		effects.Add(1)
		return "paid", nil
	})
	require.NoError(t, err)
	return mustBuildRegistry(t, []Tool{pay}), effects
}

func payRequest(id string) ToolCall {
	return ToolCall{ToolName: "pay", Input: ToolInput{CallID: id, ArgsJSON: []byte("{}")}}
}

func TestExplicitViewScope(t *testing.T) {
	for _, name := range []string{"absent", "nil", "empty", "zero view", "empty view", "allowed", "all", "duplicate", "policy"} {
		t.Run(name, func(t *testing.T) {
			// Arrange.
			reg, effects := payRegistry(t)
			var exec scopedExecutor
			var err error
			var approved []string
			switch name {
			case "absent":
				exec, err = reg.Subset()
			case "nil":
				exec, err = reg.Subset(approved...)
			case "empty":
				exec, err = reg.Subset([]string{}...)
			case "zero view":
				exec, err = reg.View(RegistryViewSpec{})
			case "empty view":
				exec, err = reg.View(RegistryViewSpec{ToolNames: []string{}})
			case "allowed":
				exec, err = reg.View(RegistryViewSpec{ToolNames: []string{"pay"}})
			case "all":
				exec, err = reg.View(RegistryViewSpec{ToolNames: reg.ToolNames()})
			case "duplicate":
				exec, err = reg.Subset("pay", "pay")
			case "policy":
				exec, err = reg.View(
					RegistryViewSpec{
						ToolNames: reg.ToolNames(),
						PolicyID:  "blocked",
						Policy: PolicyFunc(
							func(context.Context, PolicyRequest) Decision { return DenyDecision("revoked") },
						),
					},
				)
			}
			require.NoError(t, err)
			visible := name == "allowed" || name == "all" || name == "duplicate" || name == "policy"
			checkPayScope(t, exec, effects, visible, visible && name != "policy")
		})
	}
}

func checkPayScope(t *testing.T, exec scopedExecutor, effects *atomic.Int32, visible, allowed bool) {
	t.Helper()
	// Act.
	ms, err := exec.ManifestSet()
	require.NoError(t, err)
	single := exec.Execute(t.Context(), payRequest("single"), func(Chunk) error { return nil })
	var iterErr error
	for _, e := range exec.ExecuteIter(t.Context(), payRequest("iter")) {
		iterErr = errors.Join(iterErr, e)
	}
	var batch []Chunk
	batchErr := exec.ExecuteBatchStream(
		t.Context(),
		[]ToolCall{payRequest("one"), payRequest("two")},
		func(c Chunk) error { batch = append(batch, c); return nil },
	)
	// Assert.
	require.Equal(t, visible, ms.Has("pay"))
	require.ElementsMatch(t, ms.Names(), exec.ToolNames())
	if !visible {
		require.Empty(t, exec.ToolNames())
	}
	require.NoError(t, batchErr)
	require.Len(t, batch, 2)
	require.ElementsMatch(t, []string{"one", "two"}, []string{batch[0].CallID, batch[1].CallID})
	for _, c := range batch {
		require.Equal(t, !allowed, c.IsError)
	}
	if allowed {
		require.NoError(t, single)
		require.NoError(t, iterErr)
		require.EqualValues(t, 4, effects.Load())
	} else {
		require.Error(t, single)
		require.Error(t, iterErr)
		require.Zero(t, effects.Load())
	}
}

func TestViewAuthorityAndSessionBudget(t *testing.T) {
	// Arrange.
	reg, effects := payRegistry(t)
	empty, err := reg.View(RegistryViewSpec{})
	require.NoError(t, err)
	s, err := empty.NewSession()
	require.NoError(t, err)
	call := payRequest("scope")
	call.Env = NewRunEnv(s)
	yield := func(Chunk) error { return nil }
	// Act / Assert. The same environment cannot transfer registry authority.
	require.Error(t, s.Execute(t.Context(), call, yield))
	var denied []Chunk
	require.NoError(
		t,
		empty.ExecuteBatchStream(
			t.Context(),
			[]ToolCall{call},
			func(c Chunk) error { denied = append(denied, c); return nil },
		),
	)
	require.Len(t, denied, 1)
	require.True(t, denied[0].IsError)
	require.Zero(t, effects.Load())
	require.NoError(t, reg.ExecuteBatchStream(t.Context(), []ToolCall{call}, yield))
	require.EqualValues(t, 1, effects.Load())
	full, err := reg.View(RegistryViewSpec{ToolNames: reg.ToolNames()})
	require.NoError(t, err)
	limited, err := full.NewSession(
		WithRunPolicy(RunPolicy{AllowedTools: []string{}, CatalogRequiredTools: []string{"pay"}}),
		WithMaxCalls(1),
	)
	require.NoError(t, err)
	require.NoError(t, limited.Execute(t.Context(), payRequest("first"), yield))
	require.ErrorIs(t, limited.Execute(t.Context(), payRequest("second"), yield), ErrMaxCallsExceeded)
	require.EqualValues(t, 2, effects.Load())
	_, err = empty.NewSession(WithRunPolicy(RunPolicy{CatalogRequiredTools: []string{"pay"}}))
	require.Error(t, err)
	_, err = reg.View(RegistryViewSpec{RequiredToolNames: []string{"pay"}})
	require.Error(t, err)
	_, err = reg.View(RegistryViewSpec{ToolNames: []string{"unknown"}})
	require.Error(t, err)
}

func TestEmptyViewCheckpoint(t *testing.T) {
	// Arrange.
	reg, effects := payRegistry(t)
	view, err := reg.View(RegistryViewSpec{ToolNames: []string{}})
	require.NoError(t, err)
	s, err := view.NewSession()
	require.NoError(t, err)
	cp, err := s.ExportCheckpoint()
	require.NoError(t, err)
	// Act.
	raw, err := json.Marshal(cp)
	require.NoError(t, err)
	var saved SessionCheckpoint
	require.NoError(t, json.Unmarshal(raw, &saved))
	copyJSON, err := json.Marshal(view.Snapshot())
	require.NoError(t, err)
	var snapshot RegistryViewSnapshot
	require.NoError(t, json.Unmarshal(copyJSON, &snapshot))
	restored, err := reg.RestoreView(snapshot, nil)
	require.NoError(t, err)
	resumed, err := restored.NewSessionFromCheckpoint(saved)
	require.NoError(t, err)
	// Assert.
	require.Contains(t, string(copyJSON), `"tool_names":[]`)
	for _, binding := range []SessionBinding{saved.Binding, saved.Snapshot.Binding(), resumed.Binding()} {
		require.Equal(t, view.Snapshot().ID, binding.View.ID)
		require.Equal(t, []string{}, binding.View.ToolNames)
		require.Equal(t, []string{}, binding.ToolNames)
	}
	require.Error(t, resumed.Execute(t.Context(), payRequest("resume"), func(Chunk) error { return nil }))
	checkPayScope(t, restored, effects, false, false)
	require.Error(t, resumed.Rebind(reg))
	full, err := reg.View(RegistryViewSpec{ToolNames: reg.ToolNames()})
	require.NoError(t, err)
	require.Error(t, full.RebindSession(resumed))
	_, err = full.NewSessionFromCheckpoint(cp)
	require.Error(t, err)
}

func TestCheckpointRejectsMalformedView(t *testing.T) {
	// Arrange.
	reg, _ := payRegistry(t)
	view, err := reg.View(RegistryViewSpec{ToolNames: []string{}})
	require.NoError(t, err)
	s, err := view.NewSession()
	require.NoError(t, err)
	cp, err := s.ExportCheckpoint()
	require.NoError(t, err)
	raw, err := json.Marshal(cp)
	require.NoError(t, err)
	for _, inner := range []bool{false, true} {
		for name, value := range map[string]any{"null": nil, "missing": nil, "typed": 42, "full": []string{"pay"}, "owner": "changed", "manifest_digest": "stale", "policy_digest": "stale", "id": "wrong"} {
			t.Run(name, func(t *testing.T) {
				var doc map[string]any
				require.NoError(t, json.Unmarshal(raw, &doc))
				parent := doc
				if inner {
					parent = doc["snapshot"].(map[string]any)
				}
				obj := parent["binding"].(map[string]any)["view"].(map[string]any)
				switch name {
				case "missing":
					delete(obj, "tool_names")
				case "null", "typed", "full":
					obj["tool_names"] = value
				default:
					obj[name] = value
				}
				// Act / Assert.
				bad, marshalErr := json.Marshal(doc)
				require.NoError(t, marshalErr)
				var parsed SessionCheckpoint
				require.Error(t, json.Unmarshal(bad, &parsed))
				if inner {
					wire, wireErr := json.Marshal(parent)
					require.NoError(t, wireErr)
					_, parseErr := NewSessionSnapshotFromJSON(wire)
					require.Error(t, parseErr)
				}
			})
		}
	}
}

func TestRootAndViewBindingIntegrity(t *testing.T) {
	// Arrange.
	reg, _ := payRegistry(t)
	root, err := NewSession(reg)
	require.NoError(t, err)
	cp, err := root.ExportCheckpoint()
	require.NoError(t, err)
	raw, err := json.Marshal(cp)
	require.NoError(t, err)
	var saved SessionCheckpoint
	require.NoError(t, json.Unmarshal(raw, &saved))
	// Act / Assert.
	restored, err := NewSessionFromCheckpoint(reg, saved)
	require.NoError(t, err)
	require.Empty(t, restored.Binding().View.ID)
	require.Nil(t, restored.Binding().View.ToolNames)
	view, err := reg.View(RegistryViewSpec{ToolNames: reg.ToolNames(), RequiredToolNames: reg.ToolNames()})
	require.NoError(t, err)
	sess, err := view.NewSession()
	require.NoError(t, err)
	good, err := sess.ExportCheckpoint()
	require.NoError(t, err)
	copyView := view.Snapshot()
	copyView.ToolNames[0] = "bad"
	copyView.RequiredToolNames[0] = "bad"
	require.Equal(t, []string{"pay"}, view.Snapshot().ToolNames)
	require.Equal(t, []string{"pay"}, view.Snapshot().RequiredToolNames)
	for name, change := range map[string]func(*SessionBinding){
		"policy":   func(b *SessionBinding) { b.PolicyDigest = "changed" },
		"schema":   func(b *SessionBinding) { b.StateSchemaDigest = "changed" },
		"manifest": func(b *SessionBinding) { b.ManifestDigest = "changed" },
		"names":    func(b *SessionBinding) { b.ToolNames[0] = "bad" },
		"view":     func(b *SessionBinding) { b.View.ToolNames[0] = "bad" },
		"required": func(b *SessionBinding) { b.View.RequiredToolNames[0] = "bad" },
		"owner":    func(b *SessionBinding) { b.View.Owner = "bad" },
	} {
		t.Run(name, func(t *testing.T) {
			bad := good
			bad.Binding = good.Snapshot.Binding()
			change(&bad.Binding)
			_, restoreErr := view.NewSessionFromCheckpoint(bad)
			require.Error(t, restoreErr)
			require.Equal(t, good.Binding, good.Snapshot.Binding())
		})
	}
}

func TestCheckpointRejectsSwappedBinding(t *testing.T) {
	// Arrange.
	reg, _ := payRegistry(t)
	var checkpoints []SessionCheckpoint
	for _, owner := range []string{"first", "second"} {
		v, err := reg.View(RegistryViewSpec{Owner: owner})
		require.NoError(t, err)
		s, err := v.NewSession()
		require.NoError(t, err)
		cp, err := s.ExportCheckpoint()
		require.NoError(t, err)
		checkpoints = append(checkpoints, cp)
	}
	// Act.
	checkpoints[0].Binding = checkpoints[1].Binding
	raw, err := json.Marshal(checkpoints[0])
	require.NoError(t, err)
	var parsed SessionCheckpoint
	// Assert.
	require.Error(t, json.Unmarshal(raw, &parsed))
	require.Error(t, json.Unmarshal([]byte("{}"), &parsed))
}

func TestViewRequiresCanonicalList(t *testing.T) {
	// Arrange.
	reg, _ := payRegistry(t)
	v, err := reg.View(RegistryViewSpec{})
	require.NoError(t, err)
	raw, err := json.Marshal(v.Snapshot())
	require.NoError(t, err)
	for _, field := range []string{`"TOOL_NAMES":[]`, `"tool_names":null,"tool_names":[]`, `"tool_names":[null]`} {
		// Act.
		bad := strings.Replace(string(raw), `"tool_names":[]`, field, 1)
		dst := v.Snapshot()
		// Assert.
		require.Error(t, json.Unmarshal([]byte(bad), &dst))
		require.Equal(t, v.Snapshot(), dst)
	}
	var nilView *RegistryView
	require.Error(t, nilView.ExecuteBatchStream(t.Context(), nil, nil))
}

func TestViewStorageEnvelope(t *testing.T) {
	// Arrange.
	reg, _ := payRegistry(t)
	view, err := reg.View(RegistryViewSpec{ToolNames: reg.ToolNames()})
	require.NoError(t, err)
	s, err := view.NewSession()
	require.NoError(t, err)
	cp, err := s.ExportCheckpoint()
	require.NoError(t, err)
	type envelope struct {
		Workspace  string               `json:"workspace"`
		Checkpoint SessionCheckpoint    `json:"checkpoint"`
		View       RegistryViewSnapshot `json:"view"`
	}
	original := envelope{"host", cp, view.Snapshot()}
	// Act.
	raw, err := json.Marshal(original)
	require.NoError(t, err)
	var restored envelope
	require.NoError(t, json.Unmarshal(raw, &restored))
	// Assert.
	require.Equal(t, original.Workspace, restored.Workspace)
	require.Equal(t, original.View, restored.View)
	require.Equal(t, cp.Binding, restored.Checkpoint.Binding)
	t.Run("embedded view", func(t *testing.T) {
		type embedded struct {
			RegistryViewSnapshot

			Workspace string `json:"workspace"`
		}
		// Model the old flat wire without promoting the new MarshalJSON.
		type legacySnapshot RegistryViewSnapshot
		type legacy struct {
			legacySnapshot

			Workspace string `json:"workspace"`
		}
		data, encodeErr := json.Marshal(legacy{legacySnapshot(original.View), original.Workspace})
		require.NoError(t, encodeErr)
		require.Error(t, json.Unmarshal(data, &embedded{}))
	})
	t.Run("embedded checkpoint", func(t *testing.T) {
		type embedded struct {
			SessionCheckpoint

			Workspace string `json:"workspace"`
		}
		data, encodeErr := json.Marshal(embedded{cp, original.Workspace})
		require.NoError(t, encodeErr)
		require.Error(t, json.Unmarshal(data, &embedded{}))
	})
}

func TestLargeViewStorage(t *testing.T) {
	// Arrange.
	reg, _ := payRegistry(t)
	required := make([]string, 100000)
	for i := range required {
		required[i] = "pay"
	}
	v, err := reg.View(RegistryViewSpec{ToolNames: []string{"pay", "pay"}, RequiredToolNames: required})
	require.NoError(t, err)
	// Act.
	raw, err := json.Marshal(v.Snapshot())
	require.NoError(t, err)
	var stored RegistryViewSnapshot
	require.NoError(t, json.Unmarshal(raw, &stored))
	restored, err := reg.RestoreView(stored, nil)
	// Assert.
	require.NoError(t, err)
	require.Equal(t, v.Snapshot().ID, restored.Snapshot().ID)
	require.Equal(t, []string{"pay"}, stored.ToolNames)
}

func TestViewFirstBatchConcurrentShutdown(t *testing.T) {
	for range 256 {
		// Arrange.
		reg, err := NewRegistry()
		require.NoError(t, err)
		view, err := reg.View(RegistryViewSpec{})
		require.NoError(t, err)
		var wg sync.WaitGroup
		begin := make(chan struct{})
		var batchErr, shutdownErr error
		var denied bool
		// Act.
		wg.Go(func() {
			<-begin
			batchErr = view.ExecuteBatchStream(
				t.Context(),
				[]ToolCall{payRequest("first")},
				func(c Chunk) error { denied = c.IsError; return nil },
			)
		})
		wg.Go(func() { <-begin; shutdownErr = reg.Shutdown(t.Context()) })
		close(begin)
		wg.Wait()
		// Assert.
		require.NoError(t, batchErr)
		require.NoError(t, shutdownErr)
		require.True(t, denied)
		require.False(t, reg.state.tryStartExecution())
	}
}

func TestViewShutdownWaitsForAfterHook(t *testing.T) {
	for _, batch := range []bool{false, true} {
		synctest.Test(t, func(t *testing.T) {
			// Arrange.
			entered, release := make(chan struct{}), make(chan struct{})
			tool, err := NewTool(
				"pay",
				"Pay",
				func(context.Context, *RunEnv, struct{}) (string, error) { return "paid", nil },
			)
			require.NoError(t, err)
			reg := mustBuildRegistry(
				t,
				[]Tool{AsAsyncTool(tool)},
				WithOnAfterExecute(
					func(context.Context, ToolCall, ExecutionSummary, time.Duration) { close(entered); <-release },
				),
			)
			view, err := reg.View(RegistryViewSpec{ToolNames: reg.ToolNames()})
			require.NoError(t, err)
			yield := func(Chunk) error { return nil }
			finished := make(chan error, 1)
			// Act.
			go func() {
				if batch {
					finished <- view.ExecuteBatchStream(t.Context(), []ToolCall{payRequest("hook")}, yield)
					return
				}
				finished <- view.Execute(t.Context(), payRequest("hook"), yield)
			}()
			<-entered
			synctest.Wait()
			ctx, cancel := context.WithTimeout(t.Context(), time.Second)
			defer cancel()
			waitErr := reg.Shutdown(ctx)
			close(release)
			// Assert.
			require.NoError(t, <-finished)
			require.ErrorIs(t, waitErr, context.DeadlineExceeded)
			require.NoError(t, view.Shutdown(t.Context()))
		})
	}
}

func TestViewIdentityRequiresUnicode(t *testing.T) {
	// Arrange.
	reg, _ := payRegistry(t)
	invalid := string([]byte{0xff})
	view, err := reg.View(RegistryViewSpec{Owner: "�", Reason: "�"})
	require.NoError(t, err)
	session, err := view.NewSession()
	require.NoError(t, err)
	saved, err := session.ExportCheckpoint()
	require.NoError(t, err)
	raw, err := json.Marshal(view.Snapshot())
	require.NoError(t, err)
	// Act / Assert. Corrupt input must not collapse to a real replacement rune.
	for _, spec := range []RegistryViewSpec{{Owner: invalid}, {Reason: invalid}} {
		_, err = reg.View(spec)
		require.Error(t, err)
	}
	for _, field := range []string{"owner", "reason"} {
		bad := saved
		if field == "owner" {
			bad.Binding.View.Owner = invalid
		} else {
			bad.Binding.View.Reason = invalid
		}
		_, err = reg.RestoreView(bad.Binding.View, nil)
		require.Error(t, err)
		_, err = view.NewSessionFromCheckpoint(bad)
		require.Error(t, err)
	}
	for _, bad := range []string{invalid, `\ud800`, `\uDC00`} {
		wire := strings.Replace(string(raw), "�", bad, 1)
		var restored RegistryViewSnapshot
		require.Error(t, json.Unmarshal([]byte(wire), &restored))
	}
}

func TestViewIdentityUnicodeRoundTrip(t *testing.T) {
	// Arrange.
	reg, _ := payRegistry(t)
	view, err := reg.View(RegistryViewSpec{Owner: "�🙂", Reason: `\ud800`})
	require.NoError(t, err)
	raw, err := json.Marshal(view.Snapshot())
	require.NoError(t, err)
	wire := strings.Replace(string(raw), "�🙂", `\ufffd\uD83D\ude42`, 1)
	// Act.
	var restored RegistryViewSnapshot
	err = json.Unmarshal([]byte(wire), &restored)
	// Assert.
	require.NoError(t, err)
	require.Equal(t, view.Snapshot(), restored)
}

func TestManifestBindingRejectsAmbiguousFields(t *testing.T) {
	// Arrange.
	invalid := string([]byte{0xff})
	for _, tc := range []struct {
		description string
		option      ToolOption
	}{
		{"p\x00x", WithVersion("1")}, {"p", WithVersion("x\x001")}, {"p", WithTags(invalid)}, {"p", WithRequirements(ToolRequirements{Permissions: []Permission{Permission(invalid)}})},
	} {
		tool, err := NewTool(
			"pay",
			tc.description,
			func(context.Context, *RunEnv, struct{}) (string, error) { return "paid", nil },
			tc.option,
		)
		require.NoError(t, err)
		reg := mustBuildRegistry(t, []Tool{tool})
		// Act.
		_, viewErr := reg.View(RegistryViewSpec{ToolNames: reg.ToolNames()})
		_, rootErr := NewSession(reg)
		// Assert.
		require.Error(t, viewErr)
		require.Error(t, rootErr)
	}
}

func TestBindingRejectsInvalidPolicyAndStorage(t *testing.T) {
	// Arrange.
	invalid := string([]byte{0xff})
	reg, _ := payRegistry(t)
	policy := PolicyFunc(func(context.Context, PolicyRequest) Decision { return AllowDecision() })
	view, err := reg.View(RegistryViewSpec{Owner: "�"})
	require.NoError(t, err)
	session, err := view.NewSession()
	require.NoError(t, err)
	cp, err := session.ExportCheckpoint()
	require.NoError(t, err)
	// Act.
	cp.Binding.View.Owner = invalid
	_, viewErr := reg.View(RegistryViewSpec{Policy: policy, PolicyID: invalid})
	_, rootErr := NewRegistryBuilder(WithPolicy(invalid, policy)).Build()
	_, snapErr := json.Marshal(cp.Binding.View)
	_, saveErr := json.Marshal(cp)
	// Assert.
	require.Error(t, viewErr)
	require.Error(t, rootErr)
	require.Error(t, snapErr)
	require.Error(t, saveErr)
}

func TestBindingRejectsAmbiguousStateSchema(t *testing.T) {
	// Arrange.
	codecs := NewStateCodecRegistry()
	for _, field := range []string{"a\x00b", string([]byte{0xff})} {
		// Act.
		err := RegisterJSONCodec[string](codecs, field)
		schemaErr := codecs.RegisterFromPrototype("ok", "", WithStateSlotSchemaID(field))
		// Assert.
		require.Error(t, err)
		require.Error(t, schemaErr)
	}
}

func TestBindingStandaloneDecoder(t *testing.T) {
	// Arrange.
	reg, _ := payRegistry(t)
	view, err := reg.View(RegistryViewSpec{ToolNames: reg.ToolNames()})
	require.NoError(t, err)
	session, err := view.NewSession()
	require.NoError(t, err)
	raw, err := json.Marshal(session.Binding())
	require.NoError(t, err)
	type host struct {
		Binding SessionBinding `json:"binding"`
	}
	for _, prefix := range []string{`"extra":0,`, `"tool_names":null,`, `"TOOL_NAMES":null,`, `"policy_digest":"\ud800",`} {
		// Act.
		var value host
		err = json.Unmarshal([]byte(`{"binding":{`+prefix+string(raw[1:])+"}"), &value)
		// Assert.
		require.Error(t, err)
	}
}

func TestSchemaIdentityBeforeNormalization(t *testing.T) {
	// Arrange.
	invalid := string([]byte{0xff})
	schema := map[string]any{"type": "object", "description": invalid}
	handler := func(context.Context, *RunEnv, struct{}) (string, error) { return "ok", nil }
	type description struct {
		Text string `json:"description"`
	}
	type promoted struct{ description }
	base, err := NewTool("pay", "pay", handler)
	require.NoError(t, err)
	wrapped := OverrideTool(
		base,
		WithNewParameters(map[string]any{"properties": map[string]any{"a": promoted{description{invalid}}}}),
	)
	reg := mustBuildRegistry(t, []Tool{wrapped})
	// Act.
	_, outputErr := NewTool("pay", "pay", handler, WithOutputSchema(schema))
	_, proxyErr := NewProxyTool(
		"pay",
		"pay",
		[]byte(`{"type":"object","description":"`+invalid+`"}`),
		func(context.Context, *RunEnv, []byte, func(Chunk) error) error { return nil },
	)
	_, dynamicErr := NewDynamicToolFromSpec(
		DynamicToolSpec{
			Name:        "pay",
			Description: "pay",
			Schema:      MapSchemaProvider(schema),
			Handler:     func(context.Context, *RunEnv, map[string]any, func(Chunk) error) error { return nil },
		},
	)
	_, viewErr := reg.View(RegistryViewSpec{ToolNames: reg.ToolNames()})
	// Assert.
	require.Error(t, outputErr)
	require.Error(t, proxyErr)
	require.Error(t, dynamicErr)
	require.Error(t, viewErr)
}

func TestGeneratedSchemaIdentity(t *testing.T) {
	type token string
	type nested struct {
		Values map[string][]*token `json:"values"`
	}
	type tagged struct {
		Value string `json:"value" jsonschema:"\xff"`
	}
	for _, tc := range []struct {
		kind, format string
		valid        bool
	}{
		{"string", "\xff", false}, {"\xfe", "ok", false}, {"string", "�", true},
	} {
		// Arrange.
		schemas := NewSchemaRegistry()
		schemas.RegisterType(token(""), tc.kind, tc.format)
		// Act.
		_, inputErr := NewTool(
			"pay",
			"pay",
			func(context.Context, *RunEnv, nested) (string, error) { return "", nil },
			WithSchemaRegistry(schemas),
		)
		_, outputErr := NewTool(
			"pay",
			"pay",
			func(context.Context, *RunEnv, struct{}) (nested, error) { return nested{}, nil },
			WithSchemaRegistry(schemas),
		)
		// Assert.
		if tc.valid {
			require.NoError(t, inputErr)
			require.NoError(t, outputErr)
		} else {
			require.Error(t, inputErr)
			require.Error(t, outputErr)
		}
	}
	// Arrange / Act.
	_, err := NewTool("pay", "pay", func(context.Context, *RunEnv, tagged) (string, error) { return "", nil })
	// Assert.
	require.Error(t, err)
}

type versionedViewTool struct {
	Tool

	version string
}

func (v *versionedViewTool) Manifest() ToolManifest {
	manifest := v.Tool.Manifest()
	manifest.Version = v.version
	return manifest
}

func TestViewDriftPreventsSessionPublication(t *testing.T) {
	// Arrange.
	base, _ := payRegistry(t)
	tool := &versionedViewTool{Tool: base.GetAllTools()[0], version: "1"}
	reg := mustBuildRegistry(t, []Tool{tool})
	spec := RegistryViewSpec{ToolNames: reg.ToolNames()}
	view, err := reg.View(spec)
	require.NoError(t, err)
	original, err := view.NewSession()
	require.NoError(t, err)
	cp, err := original.ExportCheckpoint()
	require.NoError(t, err)
	codecs := NewStateCodecRegistry()
	// Act.
	tool.version = "2"
	stale, err := view.NewSession(WithStateCodecRegistry(codecs))
	// Assert.
	require.Error(t, err)
	require.Nil(t, stale)
	require.NoError(t, RegisterJSONCodec[string](codecs, "late"))
	require.Error(t, view.RebindSession(original))
	_, err = view.NewSessionFromCheckpoint(cp)
	require.Error(t, err)
	current, err := reg.View(spec)
	require.NoError(t, err)
	require.NotEqual(t, view.Snapshot().ID, current.Snapshot().ID)
	_, err = current.NewSession()
	require.NoError(t, err)
}

func TestPrototypeBindingUsesHostSchemaVersion(t *testing.T) {
	// Arrange.
	reg, _ := payRegistry(t)
	view, err := reg.View(RegistryViewSpec{})
	require.NoError(t, err)
	old, current := NewStateCodecRegistry(), NewStateCodecRegistry()
	require.NoError(t, old.RegisterFromPrototype("id", "", WithStateSlotSchemaID("payment")))
	require.NoError(t, current.RegisterFromPrototype("id", "", WithStateSlotSchemaID("recipient")))
	session, err := view.NewSession(WithStateCodecRegistry(old))
	require.NoError(t, err)
	saved, err := session.ExportCheckpoint()
	require.NoError(t, err)
	// Act.
	restored, err := view.NewSessionFromCheckpoint(saved, WithStateCodecRegistry(current))
	// Assert.
	require.Error(t, err)
	require.Nil(t, restored)
}

type renamedViewTool struct {
	Tool

	name string
}

func (tool *renamedViewTool) Manifest() ToolManifest {
	m := tool.Tool.Manifest()
	m.Name = tool.name
	return m
}

func TestViewRejectsSwappedToolNames(t *testing.T) {
	// Arrange.
	base, _ := payRegistry(t)
	pay := &renamedViewTool{Tool: base.GetAllTools()[0], name: "pay"}
	read := &renamedViewTool{Tool: base.GetAllTools()[0], name: "read"}
	reg := mustBuildRegistry(t, []Tool{pay, read})
	view, err := reg.View(RegistryViewSpec{ToolNames: reg.ToolNames()})
	require.NoError(t, err)
	session, err := view.NewSession()
	require.NoError(t, err)
	saved, err := session.ExportCheckpoint()
	require.NoError(t, err)
	codecs := NewStateCodecRegistry()
	// Act.
	pay.name, read.name = read.name, pay.name
	_, catalogErr := view.ManifestSet()
	_, constructionErr := view.NewSession(WithStateCodecRegistry(codecs))
	_, restoreErr := reg.RestoreView(view.Snapshot(), nil)
	_, resumeErr := view.NewSessionFromCheckpoint(saved)
	rebindErr := view.RebindSession(session)
	// Assert.
	require.Error(t, catalogErr)
	require.Error(t, constructionErr)
	require.Error(t, restoreErr)
	require.Error(t, resumeErr)
	require.Error(t, rebindErr)
	require.NoError(t, RegisterJSONCodec[string](codecs, "late"))
}

func TestViewPolicyDenialOwnsItsDiagnosticCause(t *testing.T) {
	for _, cause := range []error{context.DeadlineExceeded, context.Canceled, ErrTimeout, ErrStreamAborted, ErrPause, ErrYield, ErrHalt, ErrHostEvent} {
		t.Run(cause.Error(), func(t *testing.T) {
			// Arrange.
			reg, effects := payRegistry(t)
			policy := mustAuthorizerPolicy(t, stubAuthorizer{err: cause})
			view, err := reg.View(RegistryViewSpec{ToolNames: reg.ToolNames(), Policy: policy, PolicyID: "gate"})
			require.NoError(t, err)
			session, err := view.NewSession()
			require.NoError(t, err)
			calls := []ToolCall{payRequest("one"), payRequest("two")}
			// Act.
			single := view.Execute(t.Context(), calls[0], func(Chunk) error { return nil })
			outcome, runErr := session.RunCall(t.Context(), calls[0])
			var iterErrors []error
			for _, seq := range []iter.Seq2[Chunk, error]{view.ExecuteIter(t.Context(), calls[0]), session.ExecuteIter(t.Context(), calls[1])} {
				for _, iterErr := range seq {
					iterErrors = append(iterErrors, iterErr)
				}
			}
			var chunks []Chunk
			batchErr := view.ExecuteBatchStream(
				t.Context(),
				calls,
				func(c Chunk) error { chunks = append(chunks, c); return nil },
			)
			// Assert.
			require.Zero(t, effects.Load())
			require.ErrorIs(t, single, cause)
			require.ErrorIs(t, single, ErrPolicyDenied)
			require.False(t, IsControlError(single))
			require.ErrorIs(t, runErr, ErrPolicyDenied)
			require.Equal(t, OutcomeInfrastructureError, outcome.Status)
			require.Len(t, iterErrors, 2)
			for _, iterErr := range iterErrors {
				require.ErrorIs(t, iterErr, ErrPolicyDenied)
				require.ErrorIs(t, iterErr, cause)
			}
			require.NoError(t, batchErr)
			require.Len(t, chunks, 2)
			require.ElementsMatch(t, []string{"one", "two"}, []string{chunks[0].CallID, chunks[1].CallID})
			for _, c := range append(chunks, NewErrorChunkFromErr(single)) {
				require.True(t, c.IsError)
				te := executionErrorFromChunk(c)
				require.Equal(t, CodePolicyDenied, te.Code)
				require.False(t, te.Retryable)
			}
		})
	}
}

func TestViewDenialRespectsActualCancellation(t *testing.T) {
	// Arrange.
	reg, effects := payRegistry(t)
	policy := mustAuthorizerPolicy(t, stubAuthorizer{err: context.Canceled})
	view, err := reg.View(RegistryViewSpec{ToolNames: reg.ToolNames(), Policy: policy, PolicyID: "gate"})
	require.NoError(t, err)
	calls := []ToolCall{payRequest("one"), payRequest("two")}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	delivered := 0
	yield := func(Chunk) error { delivered++; return errors.New("client closed") }
	// Act.
	canceled := view.ExecuteBatchStream(ctx, calls, yield)
	for range view.ExecuteIter(ctx, calls[0]) {
		delivered++
	}
	aborted := view.ExecuteBatchStream(t.Context(), calls, yield)
	// Assert.
	require.ErrorIs(t, canceled, context.Canceled)
	require.ErrorIs(t, aborted, ErrStreamAborted)
	require.Equal(t, 1, delivered)
	require.Zero(t, effects.Load())
}

func TestAuthorizerBatchKeepsDiagnosticsLocal(t *testing.T) {
	// Arrange.
	reg, effects := payRegistry(t)
	cause := fmt.Errorf("private host detail: %w", context.DeadlineExceeded)
	policy := mustAuthorizerPolicy(t, stubAuthorizer{err: cause})
	view, err := reg.View(RegistryViewSpec{ToolNames: reg.ToolNames(), Policy: policy, PolicyID: "gate"})
	require.NoError(t, err)
	call := payRequest("private")
	// Act.
	single := view.Execute(t.Context(), call, func(Chunk) error { return nil })
	var chunks []Chunk
	batchErr := view.ExecuteBatchStream(
		t.Context(),
		[]ToolCall{call},
		func(c Chunk) error { chunks = append(chunks, c); return nil },
	)
	// Assert.
	require.ErrorIs(t, single, cause)
	require.NoError(t, batchErr)
	require.Zero(t, effects.Load())
	require.Len(t, chunks, 1)
	require.NotContains(t, string(chunks[0].Data), "private host detail")
	require.NotContains(t, string(chunks[0].Data), "Retry later")
}

func TestDecisionDiagnosticAcrossNestedCalls(t *testing.T) {
	for _, code := range []ErrorCode{CodePolicyDenied, CodeValidationFailed, CodeBudgetExceeded, CodeInternal, CodeTimeout, "PAY_NOT_ALLOWED"} {
		for _, cause := range []error{context.DeadlineExceeded, ErrTimeout, ErrPause, ErrStreamAborted, fmt.Errorf("private host detail: %w", context.Canceled)} {
			t.Run(string(code)+"/"+cause.Error(), func(t *testing.T) {
				checkDecisionDiagnostic(t, code, cause)
			})
		}
	}
}

func checkDecisionDiagnostic(t *testing.T, code ErrorCode, cause error) {
	t.Helper()
	// Arrange.
	base, effects := payRegistry(t)
	var session *Session
	parent, err := NewProxyTool(
		"parent",
		"parent",
		[]byte(`{"type":"object"}`),
		func(ctx context.Context, env *RunEnv, _ []byte, yield func(Chunk) error) error {
			child := payRequest("child")
			child.Env = env
			return session.Execute(ctx, child, yield)
		},
	)
	require.NoError(t, err)
	reg := mustBuildRegistry(t, []Tool{base.GetAllTools()[0], parent})
	policy := PolicyFunc(func(_ context.Context, r PolicyRequest) Decision {
		if r.Manifest.Name != "pay" {
			return AllowDecision()
		}
		d := DenyDecision("revoked", "account")
		if errors.Is(cause, context.Canceled) {
			d.Reason = "blocked malformed error chunk"
			d.SafeMessage = "revoked"
		}
		d.Code, d.Err = code, cause
		return d
	})
	view, err := reg.View(RegistryViewSpec{ToolNames: reg.ToolNames(), Policy: policy, PolicyID: "gate"})
	require.NoError(t, err)
	session, err = view.NewSession()
	require.NoError(t, err)
	for _, name := range []string{"pay", "parent"} {
		// Act.
		call := payRequest(name)
		call.ToolName = name
		call.Env = NewRunEnv(session)
		var iterErrors []error
		for _, iterErr := range view.ExecuteIter(t.Context(), call) {
			iterErrors = append(iterErrors, iterErr)
		}
		var chunks []Chunk
		batchErr := view.ExecuteBatchStream(
			t.Context(),
			[]ToolCall{call},
			func(c Chunk) error { chunks = append(chunks, c); return nil },
		)
		// Assert.
		require.Len(t, iterErrors, 1)
		require.ErrorIs(t, iterErrors[0], cause)
		require.NoError(t, batchErr)
		require.Len(t, chunks, 1)
		require.True(t, chunks[0].IsError)
		var wire toolErrorWire
		require.NoError(t, json.Unmarshal(chunks[0].Data, &wire))
		require.Equal(t, code, wire.Code)
		require.False(t, wire.Retryable)
		require.Equal(t, []string{"account"}, wire.FixableArgs)
		require.NotContains(t, string(chunks[0].Data), "private host detail")
		require.Equal(t, "Error executing tool: revoked. Access denied.", wire.Message)
		require.Equal(t, wire.Message, ErrorChunkSummaryText(chunks[0], nil))
		require.Equal(t, wire.Message, ErrorChunkSummaryText(Chunk{}, iterErrors[0]))
		require.Zero(t, effects.Load())
	}
}

func TestFormattedDenialKeepsLocalDecision(t *testing.T) {
	for _, code := range []ErrorCode{CodeTimeout, CodeInternal, CodeValidationFailed, "REVOKED"} {
		t.Run(string(code), func(t *testing.T) {
			// Arrange.
			base, effects := payRegistry(t)
			var session *Session
			parent, err := NewTool(
				"parent",
				"parent",
				func(ctx context.Context, _ *RunEnv, _ struct{}) (string, error) {
					return "", session.Execute(ctx, payRequest("pay"), func(Chunk) error { return nil })
				},
			)
			require.NoError(t, err)
			outer, err := NewStreamTool(
				"outer",
				"outer",
				func(ctx context.Context, _ *RunEnv, _ struct{}, yield func(Chunk) error) error {
					call := payRequest("parent")
					call.ToolName = "parent"
					return session.Execute(ctx, call, yield)
				},
				WithTerminalStream(1024),
				WithOutputSchema(map[string]any{"type": "string"}),
			)
			require.NoError(t, err)
			reg := mustBuildRegistry(t, []Tool{base.GetAllTools()[0], WithErrorFormatter()(parent), outer})
			policy := PolicyFunc(func(_ context.Context, r PolicyRequest) Decision {
				if r.Manifest.Name != "pay" {
					return AllowDecision()
				}
				d := DenyDecision("revoked")
				d.Code, d.Err = code, ErrPause
				return d
			})
			view, err := reg.View(RegistryViewSpec{ToolNames: reg.ToolNames(), Policy: policy, PolicyID: "gate"})
			require.NoError(t, err)
			session, err = view.NewSession()
			require.NoError(t, err)
			call := payRequest("parent")
			call.ToolName = "parent"
			stream := payRequest("outer")
			stream.ToolName = "outer"

			// Act.
			o, runErr := session.RunCall(t.Context(), call)
			var chunks []Chunk
			batchErr := view.ExecuteBatchStream(
				t.Context(),
				[]ToolCall{stream},
				func(c Chunk) error { chunks = append(chunks, c); return nil },
			)
			var iterErrors []error
			for _, iterErr := range view.ExecuteIter(t.Context(), stream) {
				iterErrors = append(iterErrors, iterErr)
			}

			// Assert.
			if runErr == nil {
				runErr = o.ExecutionError
			}
			require.ErrorIs(t, runErr, ErrPause)
			require.False(t, IsControlError(runErr))
			require.Contains(t, ErrorChunkSummaryText(Chunk{}, runErr), "Access denied")
			require.NoError(t, batchErr)
			require.Len(t, chunks, 1)
			require.Equal(t, code, executionErrorFromChunk(chunks[0]).Code)
			require.Contains(t, ErrorChunkSummaryText(chunks[0], nil), "Access denied")
			require.Len(t, iterErrors, 1)
			require.ErrorIs(t, iterErrors[0], ErrPause)
			require.Zero(t, effects.Load())
		})
	}
}

func TestDenialEnvelopeCannotOverrideWire(t *testing.T) {
	// Arrange.
	d := DenyDecision("revoked")
	d.Err = ErrPause
	c := NewErrorChunkFromErr(decisionError(d))
	c.Envelope.Error.Code = CodeTimeout
	// Act.
	got := executionErrorFromChunk(c)
	// Assert.
	require.Equal(t, CodePolicyDenied, got.Code)
	require.NotErrorIs(t, got, ErrPause)
}

func TestDenialEnvelopeAgreement(t *testing.T) {
	// Arrange.
	c := NewErrorChunkFromErr(NewPolicyDeniedErrorFrom(ErrPause))
	c.Envelope.Error.Code = CodeTimeout
	c.Envelope.Error.Retryable = true
	c.Envelope.Audience = AudienceInternal
	proxy, err := NewProxyTool("proxy", "proxy", []byte(`{"type":"object"}`),
		func(_ context.Context, _ *RunEnv, _ []byte, yield func(Chunk) error) error { return yield(c) })
	require.NoError(t, err)
	s, err := NewSession(mustBuildRegistry(t, []Tool{proxy}))
	require.NoError(t, err)
	call := payRequest("proxy")
	call.ToolName = "proxy"

	// Act.
	prepared, err := prepareChunk(c)
	o, runErr := s.RunCall(t.Context(), call)

	// Assert.
	require.NoError(t, err)
	require.Error(t, runErr)
	require.Equal(t, CodePolicyDenied, o.ExecutionError.Code)
	for _, e := range []ToolEnvelope{c.ToolEnvelope(), *prepared.Envelope, o.Envelope} {
		require.Equal(t, AudienceInternal, e.Audience)
		require.Equal(t, CodePolicyDenied, e.Error.Code)
		require.False(t, e.Error.Retryable)
		require.False(t, IsControlError(e.Error))
		require.NotErrorIs(t, e.Error, ErrPause)
	}
	require.Equal(t, CodeTimeout, c.Envelope.Error.Code)
}

func TestNestedDenialDiagnosticIsNotControl(t *testing.T) {
	for _, cause := range []error{&PendingApprovalError{}, ErrPause, ErrStreamAborted, context.DeadlineExceeded} {
		// Arrange.
		wrapped := NewInternalError(fmt.Errorf("parent: %w", NewPolicyDeniedErrorFrom(cause)))

		// Act.
		err := wrapHandlerError(wrapped)
		chunk := NewErrorChunkFromErr(err)

		// Assert.
		require.ErrorIs(t, err, cause)
		require.False(t, IsControlError(err))
		require.Equal(t, CodeInternal, executionErrorFromChunk(chunk).Code)
		require.NotContains(t, strings.ToLower(ErrorChunkSummaryText(chunk, nil)), "retry")
	}
}

func TestDecisionWireValues(t *testing.T) {
	for _, code := range []ErrorCode{CodeTimeout, "DENY\xff"} {
		// Arrange.
		d := DenyDecision("rejected", "f\xff")
		d.Code, d.Err, d.SafeMessage = code, ErrPause, "revoked"
		c := NewErrorChunkFromErr(decisionError(d))
		var data bytes.Buffer
		require.NoError(t, json.Indent(&data, c.Data, "", "  "))
		c.Data, c.Envelope.Raw = data.Bytes(), bytes.Clone(data.Bytes())
		var wire toolErrorWire
		require.NoError(t, json.Unmarshal(c.Data, &wire))
		// Act.
		got := c.ToolEnvelope().Error
		// Assert.
		require.Equal(t, wire.Code, got.Code)
		require.Equal(t, wire.FixableArgs, got.FixableArgs)
		require.ErrorIs(t, got, ErrPause)
		require.False(t, IsControlError(got))
		require.Equal(t, wire.Message, ErrorChunkSummaryText(Chunk{}, got))
	}
}

func TestDenialByCodeUnderWrapper(t *testing.T) {
	for _, code := range []ErrorCode{CodePolicyDenied, CodeCapabilityDenied} {
		// Arrange.
		inner := NewPolicyDeniedErrorFrom(&PendingApprovalError{})
		inner.Code, inner.Err = code, &PendingApprovalError{}
		chunk := NewErrorChunkFromErr(inner)
		chunk.Envelope = nil
		// Act.
		err := NewInternalError(inner)
		restored := NewInternalError(chunk.ToolEnvelope().Error)
		// Assert.
		require.False(t, IsControlError(err))
		require.Contains(t, ErrorChunkSummaryText(Chunk{}, err), "Access denied")
		require.Contains(t, ErrorChunkSummaryText(Chunk{}, restored), "Access denied")
	}
}
