package mcp

import (
	"context"
	"encoding/json"
	"sync/atomic"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"
)

const resourceReadMethod = "resources/read"
const resultRevision = "2026-07-28"

type attemptKey struct{}

// The SDK may refresh the descriptor and retry on a header mismatch. The
// importer cannot authorize a new send against a different descriptor.
type importAttempt struct {
	importer   *Importer
	generation uint64
	method     string
	sent       atomic.Bool
	failure    atomic.Pointer[BridgeError]
}

func (i *Importer) singleAttempt(ctx context.Context, method string, generation uint64) context.Context {
	var a importAttempt
	a.method = method
	a.importer = i
	a.generation = generation
	return context.WithValue(ctx, attemptKey{}, &a)
}

func unsupportedResult() error {
	return &BridgeError{Kind: "unsupported result", Cause: ErrUnsupported}
}

func sendOnce(ctx context.Context, method string, req sdk.Request, next sdk.MethodHandler) (sdk.Result, error) {
	a, _ := ctx.Value(attemptKey{}).(*importAttempt)
	// CallTool refreshes via tools/list before it retries. Stop that refresh
	// inside this attempt so the original protocol error reaches the host.
	if a != nil && a.method == toolCallMethod && a.sent.Load() && method == toolListMethod {
		return nil, &BridgeError{Kind: "implicit catalog refresh", Cause: ErrUnsupported}
	}
	if a == nil || a.method != method {
		return next(ctx, method, req)
	}
	if a.sent.Swap(true) {
		// A concurrent host tools/list can refill the SDK cache between
		// invalidation and refresh. A cache hit skips list middleware and
		// reaches this guard. Keep the original rejection for reconciliation.
		if failure := a.failure.Load(); failure != nil {
			return nil, failure
		}
		return nil, &BridgeError{Kind: "repeated SDK send", Cause: ErrUnsupported}
	}
	// Host sending middleware can suspend a call after proxy admission.
	// Recheck at the last adapter boundary before handing off to the SDK.
	if err := a.importer.check(a.generation); err != nil {
		return nil, err
	}
	result, err := next(ctx, method, req)
	if err != nil {
		a.failure.Store(&BridgeError{Kind: "original SDK failure", Cause: err})
		return nil, err
	}
	session, ok := req.GetSession().(*sdk.ClientSession)
	if !ok {
		return nil, unsupportedResult()
	}
	// In particular, ReadResource may cache a successful middleware return.
	if err = checkResult(session, method, result); err != nil {
		return nil, err
	}
	return result, nil
}

// The pinned SDK's discriminator is private. Its public marshaler retains
// non-empty tags, unlike NeedsInput alone. Inspect only the top-level tag,
// never business fields. Replace this probe when a public accessor exists.
func checkResult(session *sdk.ClientSession, method string, value sdk.Result) error {
	var pending, continuation, terminal bool
	switch r := value.(type) {
	case *sdk.CallToolResult:
		if r == nil || method != toolCallMethod {
			return unsupportedResult()
		}
		pending = r.NeedsInput()
		continuation = r.InputRequests != nil || r.RequestState != ""
		terminal = r.IsError || r.StructuredContent != nil || len(r.Content) != 0
	case *sdk.ReadResourceResult:
		if r == nil || method != resourceReadMethod {
			return unsupportedResult()
		}
		pending = r.NeedsInput()
		continuation = r.InputRequests != nil || r.RequestState != ""
		terminal = len(r.Contents) != 0
	default:
		return unsupportedResult()
	}
	if pending != continuation || pending && terminal {
		return unsupportedResult()
	}
	init := session.InitializeResult()
	if init == nil {
		return unsupportedResult()
	}
	data, err := json.Marshal(value)
	if err != nil {
		return &BridgeError{Kind: "result descriptor", Cause: err}
	}
	var tag struct {
		Type string `json:"resultType"`
	}
	if err = json.Unmarshal(data, &tag); err != nil {
		return unsupportedResult()
	}
	if !negotiatedResult(init.ProtocolVersion, tag.Type, pending) {
		return unsupportedResult()
	}
	return nil
}

func negotiatedResult(version, tag string, pending bool) bool {
	switch version {
	case resultRevision:
		return pending && tag == "input_required" || !pending && tag == "complete"
	case "2025-11-25", "2025-06-18", "2025-03-26", "2024-11-05":
		return !pending && tag == ""
	default:
		return false
	}
}
