// Package agents adapts remote task creation and the toolsy-step-stream-v1
// SSE/cancel extension to toolsy.Tool. It is not a remote workflow scheduler.
package agents

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/skosovsky/toolsy"
	"github.com/skosovsky/toolsy/internal/jsonschemax"
	"github.com/skosovsky/toolsy/textprocessor"
	"github.com/skosovsky/toolsy/toolkits/httptool"
)

// ClientOptions configures the remote task HTTP/SSE extension adapter.
type ClientOptions struct {
	HTTPSettings         httptool.ClientSettings
	allowPrivateIPs      bool
	maxResponseBytes     int
	maxSSEStreamBytes    int
	streamPolicy         StreamPolicy
	cancellationObserver CancellationObserver
}

// WithAllowPrivateIPs relaxes SSRF IP blocking on the default safe transport (tests and private networks).
func WithAllowPrivateIPs(allow bool) func(*ClientOptions) {
	return func(o *ClientOptions) {
		o.allowPrivateIPs = allow
	}
}

// Client uses Agent Protocol task envelopes and the custom toolsy step-stream extension.
type Client struct {
	baseURL   string
	opts      ClientOptions
	transport *http.Client
}

// WithHTTPSettings applies explicit timeout/TLS settings to the owned safe pool.
func WithHTTPSettings(settings httptool.ClientSettings) func(*ClientOptions) {
	return func(o *ClientOptions) { o.HTTPSettings = settings }
}

// WithMaxResponseBody limits the accepted 2xx CreateTask payload (default 4 MiB).
// CancelTask and non-success responses use the HTTP status alone. Transport
// buffering and connection cleanup are independent of the payload limit.
func WithMaxResponseBody(n int) func(*ClientOptions) {
	return func(o *ClientOptions) {
		o.maxResponseBytes = n
	}
}

// WithMaxSSEStreamBytes sets the total byte budget for SSE step streams (default httptool.DefaultMaxSSEStreamBytes).
func WithMaxSSEStreamBytes(n int) func(*ClientOptions) {
	return func(o *ClientOptions) {
		o.maxSSEStreamBytes = n
	}
}

// NewClient creates an Agent Protocol client with one owned safe pool. Invalid HTTP settings fail construction.
func NewClient(baseURL string, opts ...func(*ClientOptions)) (*Client, error) {
	o := ClientOptions{
		HTTPSettings:         httptool.ClientSettings{Timeout: 0, TLSConfig: nil},
		allowPrivateIPs:      false,
		maxResponseBytes:     0,
		maxSSEStreamBytes:    0,
		streamPolicy:         DefaultStreamPolicy(),
		cancellationObserver: nil,
	}
	for _, opt := range opts {
		opt(&o)
	}
	baseURL = strings.TrimSuffix(baseURL, "/")
	redirect := httptool.CheckRedirectRemote(o.allowPrivateIPs, nil)
	client, err := httptool.NewConfiguredSafeHTTPClient(
		httptool.SafeDialOptions{ //nolint:exhaustruct_v5 // Unset fields retain safe defaults.
			AllowPrivateIPs: o.allowPrivateIPs,
		},
		func(next *http.Request, via []*http.Request) error {
			// net/http may otherwise read the intermediate body after the
			// redirect check, even on rejection. The peer need not send EOF.
			if next != nil && next.Response != nil && next.Response.Body != nil {
				_ = next.Response.Body.Close()
				next.Response.Body = http.NoBody
			}
			if err := redirect(next, via); err != nil {
				return err
			}
			next.Close = via[0].Close
			return nil
		},
		o.HTTPSettings,
	)
	if err != nil {
		return nil, err
	}
	return &Client{baseURL: baseURL, opts: o, transport: client}, nil
}

func (c *Client) maxResponseBytes() int {
	if c.opts.maxResponseBytes > 0 {
		return c.opts.maxResponseBytes
	}
	return defaultMaxResponseBytes
}

func (c *Client) maxSSEStreamBytes() int {
	if c.opts.maxSSEStreamBytes > 0 {
		return c.opts.maxSSEStreamBytes
	}
	return httptool.DefaultMaxSSEStreamBytes
}

func (c *Client) httpClient() *http.Client {
	return c.transport
}

// CloseIdleConnections releases this client's owned idle pool; active calls are unaffected.
// Stop initiating calls before disposing the configuration. This is not terminal Close.
func (c *Client) CloseIdleConnections() { c.transport.CloseIdleConnections() }

// CreateTask sends POST /ap/v1/agent/tasks with object args in additional_input. Unknown acceptance is reported explicitly.
func (c *Client) CreateTask(ctx context.Context, args json.RawMessage, authHeader string) (*Task, error) {
	if err := c.validateStreamPolicy(); err != nil {
		return nil, err
	}
	decoded, decodeErr := jsonschemax.Decode(args)
	if decodeErr != nil {
		return nil, toolsy.NewValidationError("invalid task input JSON")
	}
	if _, ok := decoded.(map[string]any); !ok {
		return nil, toolsy.NewValidationError("task additional_input must be an object")
	}
	body := createTaskRequest{AdditionalInput: args}
	raw, err := json.Marshal(body)
	if err != nil {
		return nil, fmt.Errorf("agents: marshal create task: %w", err)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.baseURL+"/ap/v1/agent/tasks", bytes.NewReader(raw))
	if err != nil {
		return nil, fmt.Errorf("agents: create request: %w", err)
	}
	req.Header.Set("Content-Type", "application/json")
	if authHeader != "" {
		req.Header.Set("Authorization", authHeader)
	}
	// #nosec G704 -- baseURL is from caller config; caller is responsible for trust.
	resp, err := c.httpClient().Do(req)
	if err != nil {
		return nil, createOutcomeError(ctx, fmt.Errorf("agents: create task: %w", err))
	}
	defer func() { _ = resp.Body.Close() }()
	if !httptool.IsSuccessStatus(resp.StatusCode) {
		return nil, createOutcomeError(ctx, fmt.Errorf("agents: create task: status %d", resp.StatusCode))
	}
	bodyBytes, err := textprocessor.ReadLimitedBytes(ctx, resp.Body, c.maxResponseBytes())
	if err != nil {
		return nil, createOutcomeError(ctx, mapCreateTaskReadError(ctx, err, c.maxResponseBytes()))
	}
	var task Task
	if err := json.Unmarshal(bodyBytes, &task); err != nil {
		outcomeErr := createOutcomeError(ctx, fmt.Errorf("agents: decode create task result: %w", err))
		if outcome, ok := errors.AsType[*RemoteOutcomeError](outcomeErr); ok {
			outcome.TaskID = task.TaskID
		}
		return nil, outcomeErr
	}
	return validateCreatedTask(&task)
}

func mapCreateTaskReadError(ctx context.Context, err error, maxBytes int) error {
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if toolsy.IsContextInterrupt(err) {
		return err
	}
	if textprocessor.IsReadLimitExceeded(err) {
		return toolsy.MapReadLimitErrorFor(err, maxBytes, "create task response", "")
	}
	return fmt.Errorf("agents: read create task response: %w", err)
}

// CancelTask requests cancellation through the custom toolsy step-stream extension.
// A successful HTTP acknowledgement does not prove remote execution stopped.
func (c *Client) CancelTask(ctx context.Context, taskID string, authHeader string) error {
	reqURL := c.baseURL + "/ap/v1/agent/tasks/" + url.PathEscape(taskID) + "/cancel"
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, reqURL, bytes.NewReader([]byte("{}")))
	if err != nil {
		return fmt.Errorf("agents: create cancel request: %w", err)
	}
	req.Header.Set("Content-Type", "application/json")
	if authHeader != "" {
		req.Header.Set("Authorization", authHeader)
	}
	// #nosec G704 -- baseURL is from caller config; caller is responsible for trust.
	resp, err := c.httpClient().Do(req)
	if err != nil {
		return fmt.Errorf("agents: cancel task: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()
	if !httptool.IsSuccessStatus(resp.StatusCode) {
		return fmt.Errorf("agents: cancel task: status %d", resp.StatusCode)
	}
	return nil
}

// StreamPolicy bounds one logical read, including reconnects. Zero reconnects disables resume.
type StreamPolicy struct {
	MaxReconnects int
	Backoff       time.Duration
	Timeout       time.Duration
	MaxEventBytes int
}

// DefaultStreamPolicy limits reads to five minutes, two reconnects and 1 MiB per event.
func DefaultStreamPolicy() StreamPolicy {
	return StreamPolicy{
		MaxReconnects: 2,
		Backoff:       time.Second,
		Timeout:       defaultStreamTimeout,
		MaxEventBytes: maxSSEScanBytes,
	}
}

// WithStreamPolicy sets reconnects, backoff, timeout and the per-event limit.
// WithMaxSSEStreamBytes sets the independent cumulative stream limit.
// Timeout and event size must be positive,
// reconnect count and backoff must be nonnegative. Invalid policy fails before dispatch.
func WithStreamPolicy(policy StreamPolicy) func(*ClientOptions) {
	return func(o *ClientOptions) { o.streamPolicy = policy }
}

func (c *Client) validateStreamPolicy() error {
	p := c.opts.streamPolicy
	if p.Timeout <= 0 || p.MaxEventBytes <= 0 || p.MaxEventBytes > maxSupportedEventBytes || p.MaxReconnects < 0 ||
		p.Backoff < 0 {
		return errors.New("agents: invalid stream policy")
	}
	return nil
}

func validateCreatedTask(task *Task) (*Task, error) {
	if strings.TrimSpace(task.TaskID) == "" || task.Artifacts == nil {
		return nil, &RemoteOutcomeError{Phase: PhaseCreate,
			Outcome: OutcomeUnknown,
			TaskID:  task.TaskID,
			Step:    nil,
			Cause:   errors.New("agents: invalid created task envelope"),
		}
	}
	return task, nil
}

func createOutcomeError(ctx context.Context, err error) error {
	if ctx.Err() != nil {
		err = ctx.Err()
	}
	remote := &RemoteOutcomeError{Phase: PhaseCreate, Outcome: OutcomeUnknown, TaskID: "", Step: nil, Cause: err}
	return interruptionOutcome(remote)
}
