package toolsy

import (
	"context"
	"encoding/json"
	"encoding/json/jsontext"
	"errors"
	"fmt"

	"github.com/google/jsonschema-go/jsonschema"

	"github.com/skosovsky/toolsy/internal/jsonschemax"
	"github.com/skosovsky/toolsy/textprocessor"
)

// ErrToolHandlerNil identifies a nil handler rejected during tool construction.
var ErrToolHandlerNil = errors.New("toolsy: tool handler must not be nil")

// tool is the internal implementation of Tool built by NewTool, NewStreamTool, NewDynamicToolFromSpec, or NewProxyTool.
type tool struct {
	manifest      ToolManifest
	manifestOwned bool
	execute       func(context.Context, *RunEnv, ToolInput, func(Chunk) error) error
	admit         func(context.Context, CallContext, ToolInput) ([]byte, error)
}

// NewTool builds a low-level Tool from a typed function that also receives [*RunEnv].
//
// For production agent execution prefer [NewTypedTool] with [ArgsBinder]
// or wrap generic tools with [NewPolicyTool]. NewTool is a low-level helper
// for tools that do not need canonical args binding or typed policy.
//
//nolint:gocognit // Construction fixes both argument and output contracts before dispatch.
func NewTool[T any, R any](
	name, description string,
	fn func(ctx context.Context, env *RunEnv, args T) (R, error),
	opts ...ToolOption,
) (Tool, error) {
	if fn == nil {
		return nil, ErrToolHandlerNil
	}
	var cfg ToolConfig
	for _, opt := range opts {
		opt(&cfg)
	}
	cfg.Schema = ensureSchemaConfig(cfg.Schema)
	ext, err := NewExtractorWithConfig[T](cfg.Schema)
	if err != nil {
		return nil, err
	}
	if len(cfg.Manifest.OutputSchema) == 0 && !hasCustomResultEncoding[R]() {
		outSchema, genErr := generateOutputSchema[R](cfg.Schema)
		if genErr != nil {
			return nil, genErr
		}
		cfg.Manifest.OutputSchema = outSchema
	}
	manifest := buildToolManifest(name, description, ext.Schema(), cfg.Manifest)
	outputValidator, err := compileResultContract(&manifest)
	if err != nil {
		return nil, err
	}
	execute := func(ctx context.Context, env *RunEnv, input ToolInput, yield func(Chunk) error) error {
		args, err := ext.ParseAndValidate(input.ArgsJSON)
		if err != nil {
			return err
		}
		return executePreparedResult(
			ctx,
			env,
			manifest,
			input,
			args,
			outputValidator,
			func(_ ToolInput, out func(Chunk) error) error {
				res, err := fn(ctx, env, args)
				if err != nil {
					return wrapHandlerError(err)
				}
				data, err := marshalToolResult(res)
				if err != nil {
					return NewInternalError(fmt.Errorf("toolsy: marshal typed result: %w", err))
				}
				var chunk Chunk
				chunk.Event = EventResult
				chunk.Data = data
				chunk.MimeType = MimeTypeJSON
				chunk.TypedResult = res
				prepared, err := prepareChunk(chunk)
				if err != nil {
					return err
				}
				if err := out(prepared); err != nil {
					return wrapYieldError(err)
				}
				return nil
			},
			yield,
		)
	}
	return &tool{
		manifest:      manifest,
		manifestOwned: true,
		execute:       execute,
		admit:         nil,
	}, nil
}

// WireJSONResult is implemented by tool handler results that are already JSON-encoded for the wire.
// Bytes must contain exactly one valid JSON value. Supply WithOutputSchema to
// describe the wire shape; the wrapper Go type is not used to infer that shape.
type WireJSONResult interface {
	WireJSON() json.RawMessage
}

func marshalToolResult(res any) ([]byte, error) {
	if wr, ok := res.(WireJSONResult); ok {
		raw := wr.WireJSON()
		if raw == nil {
			return []byte("null"), nil
		}
		if _, err := jsonschemax.Decode(raw); err != nil {
			return nil, &ResultContractError{Kind: resultInvalidJSON, Cause: err}
		}
		out := make([]byte, len(raw))
		copy(out, raw)
		return out, nil
	}
	return json.Marshal(res)
}

func generateOutputSchema[R any](cfg SchemaConfig) (map[string]any, error) {
	schemaMap, _, err := generateSchemaWithRawDefault[R](cfg, new(jsonschema.Schema))
	return schemaMap, err
}

// deepCopySchemaFromMap returns a defensive deep copy of schemaMap for mutation (strict mode, strip IDs).
func deepCopySchemaFromMap(schemaMap map[string]any) (map[string]any, error) {
	data, err := marshalManifestJSON(schemaMap)
	if err != nil {
		return nil, fmt.Errorf("failed to deep copy schema map: %w", err)
	}
	decoded, err := jsonschemax.Decode(data)
	if err != nil {
		return nil, fmt.Errorf("failed to deep copy schema map: %w", err)
	}
	schemaCopy, ok := decoded.(map[string]any)
	if !ok {
		return nil, errors.New("failed to deep copy schema map: schema must be an object")
	}
	return schemaCopy, nil
}

// rawArgsValidatedExecute builds the execute closure shared by NewProxyTool:
// unmarshal args, validate against compiled schema, then run handler with yield wrapping.
//
//nolint:gocognit
func rawArgsValidatedExecute(
	manifest ToolManifest,
	compiled schemaValidator,
	outputValidator schemaValidator,
	handler func(ctx context.Context, env *RunEnv, argsJSON []byte, yield func(Chunk) error) error,
) func(context.Context, *RunEnv, ToolInput, func(Chunk) error) error {
	return func(ctx context.Context, env *RunEnv, input ToolInput, yield func(Chunk) error) error {
		v, err := jsonschemax.DecodeInput(input.ArgsJSON)
		if err != nil {
			return wrapJSONParseError(err)
		}
		if err := validateAgainstSchema(compiled, v); err != nil {
			return err
		}
		return executePreparedResult(
			ctx,
			env,
			manifest,
			input,
			v,
			outputValidator,
			func(bound ToolInput, out func(Chunk) error) error {
				yieldWrapped := func(c Chunk) error {
					if err := out(c); err != nil {
						return wrapYieldError(err)
					}
					return nil
				}
				if err := handler(ctx, env, bound.ArgsJSON, yieldWrapped); err != nil {
					if clientCorrectable(err) {
						return err
					}
					if errors.Is(err, ErrStreamAborted) {
						return err
					}
					if IsControlError(err) {
						return err
					}
					return wrapHandlerError(err)
				}
				return nil
			},
			yield,
		)
	}
}

// NewStreamTool builds a Tool from a typed streaming function that also receives [*RunEnv].
//
// Unlike [NewTool], stream tools do not have a single typed result type R, so
// [ToolManifest.OutputSchema] is not generated automatically. Set it with
// [WithOutputSchema] for final JSON results. Callers must explicitly select
// [WithTerminalStream] or [WithIndependentStream]; MIME does not select semantics.
//
//nolint:gocognit
func NewStreamTool[T any](
	name, description string,
	fn func(ctx context.Context, env *RunEnv, args T, yield func(Chunk) error) error,
	opts ...ToolOption,
) (Tool, error) {
	if fn == nil {
		return nil, ErrToolHandlerNil
	}
	var cfg ToolConfig
	for _, opt := range opts {
		opt(&cfg)
	}
	cfg.Schema = ensureSchemaConfig(cfg.Schema)
	validator, limit, contractErr := buildStreamContract(cfg)
	if contractErr != nil {
		return nil, contractErr
	}
	cfg.Manifest.StreamMaxBytes = limit
	ext, err := NewExtractorWithConfig[T](cfg.Schema)
	if err != nil {
		return nil, err
	}
	manifest := buildToolManifest(name, description, ext.Schema(), cfg.Manifest)
	outputValidator, err := compileResultContract(&manifest)
	if err != nil {
		return nil, err
	}
	execute := func(ctx context.Context, env *RunEnv, input ToolInput, yield func(Chunk) error) error {
		args, err := ext.ParseAndValidate(input.ArgsJSON)
		if err != nil {
			return err
		}
		return executePreparedResult(
			ctx,
			env,
			manifest,
			input,
			args,
			outputValidator,
			func(_ ToolInput, out func(Chunk) error) error {
				yieldWrapped := func(c Chunk) error {
					if err := out(c); err != nil {
						return wrapYieldError(err)
					}
					return nil
				}
				if err := runStreamContract(ctx, validator, limit, func(out func(Chunk) error) error {
					return fn(ctx, env, args, out)
				}, yieldWrapped); err != nil {
					if clientCorrectable(err) {
						return err
					}
					if errors.Is(err, ErrStreamAborted) {
						return err
					}
					if IsControlError(err) {
						return err
					}
					return wrapHandlerError(err)
				}
				return nil
			},
			yield,
		)
	}
	return &tool{
		manifest:      manifest,
		manifestOwned: true,
		execute:       execute,
		admit:         nil,
	}, nil
}

// NewProxyTool creates a Tool from a raw JSON Schema (e.g. from an MCP server) and a handler that receives
// validated raw args and yield func(Chunk) error. No Go struct reflection; schema is used only for validation.
// rawJSONSchema and handler must be non-nil.
func NewProxyTool(
	name, description string,
	rawJSONSchema []byte,
	handler func(ctx context.Context, env *RunEnv, rawArgs []byte, yield func(Chunk) error) error,
	opts ...ToolOption,
) (Tool, error) {
	if handler == nil {
		return nil, ErrToolHandlerNil
	}
	var cfg ToolConfig
	for _, opt := range opts {
		opt(&cfg)
	}
	if len(rawJSONSchema) == 0 {
		return nil, errors.New("proxy schema must not be empty")
	}
	if !jsontext.Value(rawJSONSchema).IsValid(jsontext.AllowDuplicateNames(true)) {
		return nil, errors.New("failed to parse proxy schema: invalid JSON or Unicode")
	}
	decoded, err := jsonschemax.Decode(rawJSONSchema)
	if err != nil {
		return nil, fmt.Errorf("failed to parse proxy schema: %w", err)
	}
	parsed, ok := decoded.(map[string]any)
	if !ok {
		return nil, errors.New("failed to parse proxy schema: schema must be an object")
	}
	schemaCopy, err := deepCopySchemaFromMap(parsed)
	if err != nil {
		return nil, fmt.Errorf("failed to copy proxy schema: %w", err)
	}
	if cfg.Schema.Strict {
		applyStrictMode(schemaCopy)
	}
	compiled, err := jsonschemax.Compile(schemaCopy)
	if err != nil {
		return nil, fmt.Errorf("failed to compile proxy schema: %w", err)
	}
	manifest := buildToolManifest(name, description, schemaCopy, cfg.Manifest)
	outputValidator, err := compileResultContract(&manifest)
	if err != nil {
		return nil, err
	}
	execute := rawArgsValidatedExecute(manifest, compiled, outputValidator, handler)
	return &tool{
		manifest:      manifest,
		manifestOwned: true,
		execute:       execute,
		admit:         nil,
	}, nil
}

func buildToolManifest(name, description string, schema map[string]any, cfg ToolManifest) ToolManifest {
	tags := append([]string(nil), cfg.Tags...)
	return ToolManifest{
		StreamSemantics:      cfg.StreamSemantics,
		StreamMaxBytes:       cfg.StreamMaxBytes,
		Name:                 name,
		Description:          description,
		Parameters:           deepCloneMap(schema),
		OutputSchema:         deepCloneMap(cfg.OutputSchema),
		Tags:                 tags,
		Version:              cfg.Version,
		Requirements:         cloneRequirements(cfg.Requirements),
		CompletionPolicy:     cfg.CompletionPolicy,
		ReadOnly:             cfg.ReadOnly,
		RequiresConfirmation: cfg.RequiresConfirmation,
		Dangerous:            cfg.Dangerous,
		Idempotent:           cfg.Idempotent,
	}
}

func (t *tool) Manifest() ToolManifest {
	m := t.manifest
	m.Tags = append([]string(nil), t.manifest.Tags...)
	m.Parameters = deepCloneMap(t.manifest.Parameters)
	m.OutputSchema = deepCloneMap(t.manifest.OutputSchema)
	m.Requirements = cloneRequirements(t.manifest.Requirements)
	m.CompletionPolicy = t.manifest.CompletionPolicy
	m.ReadOnly = t.manifest.ReadOnly
	m.RequiresConfirmation = t.manifest.RequiresConfirmation
	m.Dangerous = t.manifest.Dangerous
	m.Idempotent = t.manifest.Idempotent
	return m
}

func (t *tool) Execute(ctx context.Context, env *RunEnv, input ToolInput, yield func(Chunk) error) error {
	if env == nil {
		env = NewRunEnv(nil)
	}
	if env.preparedDispatch {
		return NewValidationError("direct nested execution requires a fresh RunEnv or scoped executor")
	}
	// Every call owns preparation state; shared host dependencies/session remain shared.
	env = env.cloneForExecute(input.Attachments, env.async)
	return t.execute(ctx, env, input.Clone(), yield)
}

// wrapHandlerError passes through [ToolError] and control errors; wraps other errors as internal [ToolError].
func wrapHandlerError(err error) error {
	if accessDenial(err) != nil {
		return err
	}
	if requiresOutcomeReconciliation(err) {
		return NewInternalError(err)
	}
	if err == nil {
		return nil
	}
	if IsControlError(err) {
		return err
	}
	if streamErr, ok := errors.AsType[*StreamContractError](err); ok {
		return NewInternalError(streamErr)
	}
	// A handler can know that its timed-out action has an uncertain external
	// outcome. Preserve its explicit refusal to authorize a retry.
	if te, ok := AsToolError(err); ok && te.Code == CodeTimeout && !te.Retryable {
		return err
	}
	if te, ok := AsToolError(err); ok && te.Code == CodeInternal && isContextInterrupt(te.Err) {
		err = te.Err
	}
	if errors.Is(err, context.Canceled) {
		return err
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return NewTimeoutErrorFrom(err, true)
	}
	if errors.Is(err, ErrTimeout) {
		return NewTimeoutErrorFrom(err, true)
	}
	if isContextInterrupt(err) {
		return err
	}
	if textprocessor.IsReadLimitExceeded(err) {
		if mapped := MapSandboxReadLimitError(err); mapped != nil {
			return errors.Join(mapped, err)
		}
		return errors.Join(MapReadLimitError(err, 0), err)
	}
	if te, ok := AsToolError(err); ok {
		return te
	}
	return NewInternalError(err)
}

var _ Tool = (*tool)(nil)
