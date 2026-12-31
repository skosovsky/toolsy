package docker

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/moby/moby/api/types/container"
	"github.com/moby/moby/client"

	"github.com/skosovsky/toolsy"
	"github.com/skosovsky/toolsy/exectool"
	"github.com/skosovsky/toolsy/internal/sandboxfs"
)

const (
	containerWorkspace = "/workspace"
	cleanupTimeout     = 5 * time.Second
	logsTimeout        = 5 * time.Second
)

func classifySetupError(runCtx context.Context, err error, op string) error {
	if cause := runCtx.Err(); cause != nil {
		if errors.Is(cause, context.DeadlineExceeded) {
			return exectool.ErrTimeout
		}
		return cause
	}
	if errors.Is(err, context.DeadlineExceeded) || errors.Is(err, exectool.ErrTimeout) {
		return exectool.ErrTimeout
	}
	if errors.Is(err, context.Canceled) {
		return context.Canceled
	}
	if mapped := toolsy.MapSandboxReadLimitError(err); mapped != nil {
		return mapped
	}
	return fmt.Errorf("%w: %s: %w", exectool.ErrSandboxFailure, op, err)
}

// Client is the focused Docker lifecycle port used by this adapter.
// Info must truthfully report mandatory daemon capabilities; all methods must
// respect their contexts. A nonempty ContainerCreate ID transfers ownership
// of this request's container even on error. Never return an unrelated ID.
// ContainerLogs transfers a reader only on success. Close must unblock reads.
// ContainerWait delivers exactly one status or error, including on cancellation.
// The daemon must have local access to the configured workspace path.
type Client interface {
	Info(context.Context, client.InfoOptions) (client.SystemInfoResult, error)
	ContainerCreate(context.Context, client.ContainerCreateOptions) (client.ContainerCreateResult, error)
	ContainerStart(context.Context, string, client.ContainerStartOptions) (client.ContainerStartResult, error)
	ContainerWait(context.Context, string, client.ContainerWaitOptions) client.ContainerWaitResult
	ContainerLogs(context.Context, string, client.ContainerLogsOptions) (client.ContainerLogsResult, error)
	ContainerKill(context.Context, string, client.ContainerKillOptions) (client.ContainerKillResult, error)
	ContainerRemove(context.Context, string, client.ContainerRemoveOptions) (client.ContainerRemoveResult, error)
}

// Sandbox executes code in ephemeral Docker containers.
type Sandbox struct {
	client              Client
	runtimes            map[string]Runtime
	languages           []string
	policy              Policy
	workspaceRoot       string
	developmentFallback bool
	ociRuntime          string
}

// New creates a Docker-backed sandbox.
func New(opts ...Option) (*Sandbox, error) {
	o := options{
		runtimes:            defaultRuntimes(),
		policy:              DefaultPolicy(),
		client:              nil,
		clientSet:           false,
		workspaceRoot:       "",
		developmentFallback: false,
		ociRuntime:          nil,
	}
	for _, opt := range opts {
		if opt == nil {
			return nil, errors.New("docker sandbox: nil option")
		}
		opt(&o)
	}

	var ociRuntime string
	if o.ociRuntime != nil {
		ociRuntime = *o.ociRuntime
		if !runtimeName.MatchString(ociRuntime) {
			return nil, errors.New("docker sandbox: invalid OCI runtime name")
		}
	}
	if o.policy.MemoryBytes <= 0 || o.policy.CPUQuota <= 0 || o.policy.PIDs <= 0 || o.policy.TmpBytes <= 0 ||
		o.policy.OutputBytes <= 0 ||
		o.policy.InputBytes <= 0 || o.policy.MaxFiles <= 0 || o.policy.LogTimeout <= 0 {
		return nil, errors.New("docker sandbox: all policy bounds must be positive")
	}
	for language, runtime := range o.runtimes {
		if strings.TrimSpace(runtime.Image) == "" {
			return nil, fmt.Errorf("docker sandbox: runtime %q image must be non-empty", language)
		}
		if len(runtime.Command) == 0 {
			return nil, fmt.Errorf("docker sandbox: runtime %q command must be non-empty", language)
		}
		if strings.TrimSpace(runtime.ScriptName) == "" {
			return nil, fmt.Errorf("docker sandbox: runtime %q script name must be non-empty", language)
		}
	}

	cli, err := o.localClient()
	if err != nil {
		return nil, err
	}

	languages := make([]string, 0, len(o.runtimes))
	for language := range o.runtimes {
		languages = append(languages, language)
	}
	sort.Strings(languages)

	return &Sandbox{
		client:              cli,
		runtimes:            o.runtimes,
		languages:           languages,
		policy:              o.policy,
		workspaceRoot:       o.workspaceRoot,
		developmentFallback: o.developmentFallback,
		ociRuntime:          ociRuntime,
	}, nil
}

func (o options) localClient() (Client, error) {
	cli := o.client
	if o.clientSet {
		value := reflect.ValueOf(cli)
		if cli == nil || (value.Kind() == reflect.Pointer && value.IsNil()) {
			return nil, errors.New("docker sandbox: nil client")
		}
	} else {
		native, err := client.New(client.WithHostFromEnv())
		if err != nil {
			return nil, fmt.Errorf("docker sandbox: create client: %w", err)
		}
		cli = native
	}
	if native, ok := cli.(*client.Client); ok && !strings.HasPrefix(native.DaemonHost(), "unix://") {
		if !o.clientSet {
			_ = native.Close()
		}
		return nil, errors.New("docker sandbox: local unix daemon required for workspace bind")
	}

	return cli, nil
}

// SupportedLanguages returns a sorted copy of configured languages.
func (s *Sandbox) SupportedLanguages() []string {
	return append([]string(nil), s.languages...)
}

// Run executes code in an ephemeral Docker container.
//
//nolint:nonamedreturns // Deferred cleanup appends diagnostics while retaining the primary result.
func (s *Sandbox) Run(ctx context.Context, req exectool.RunRequest) (result exectool.RunResult, runErr error) {
	runtime, ok := s.runtimes[strings.TrimSpace(req.Language)]
	if !ok {
		return exectool.RunResult{}, fmt.Errorf("%w: %s", exectool.ErrUnsupportedLanguage, req.Language)
	}

	caps, err := s.Capabilities(ctx)
	if err != nil {
		return result, err
	}
	if !caps.Ready {
		return result, fmt.Errorf(
			"%w: daemon cannot enforce mandatory sandbox policy: %s",
			exectool.ErrSandboxFailure,
			strings.Join(caps.Missing, ", "),
		)
	}
	workspace, err := s.materializeWorkspace(ctx, req, runtime)
	if err != nil {
		return exectool.RunResult{}, err
	}
	defer func() {
		cleanupCtx, cancel := context.WithTimeout(context.Background(), cleanupTimeout)
		defer cancel()
		runErr = sandboxfs.WithCleanupError(
			runErr,
			"docker",
			"remove workspace",
			sandboxfs.RemoveWorkspace(cleanupCtx, workspace),
		)
	}()

	var cfg container.Config
	cfg.Image = runtime.Image

	cfg.WorkingDir = containerWorkspace
	cfg.Env = append(encodeEnv(req.Env), "PYTHONDONTWRITEBYTECODE=1", "HOME=/tmp")
	cfg.User = "65534:65534"
	cfg.Entrypoint = []string{runtime.Command[0]}
	cfg.Cmd = append([]string(nil), runtime.Command[1:]...)

	var create client.ContainerCreateOptions
	create.Config = &cfg
	create.HostConfig = hostConfig(s.policy, workspace, caps.CgroupLimitsSupported)
	create.HostConfig.Runtime = caps.Runtime
	created, err := s.client.ContainerCreate(ctx, create)
	if strings.TrimSpace(created.ID) == "" {
		missing := errors.New("no container ID returned")
		if err == nil {
			err = missing
		}
		primary := classifySetupError(ctx, err, "create container")
		return result, sandboxfs.WithCleanupError(primary, "docker", "confirm container removal", missing)
	}

	defer func() {
		cleanupCtx, cleanupCancel := context.WithTimeout(context.Background(), cleanupTimeout)
		defer cleanupCancel()
		var rmOpts client.ContainerRemoveOptions
		rmOpts.Force = true
		_, removeErr := s.client.ContainerRemove(cleanupCtx, created.ID, rmOpts)
		runErr = sandboxfs.WithCleanupError(
			runErr,
			"docker",
			"remove container",
			removeErr,
		)
	}()

	// A partially decoded response can carry both the owned ID and an error.
	if err != nil || ctx.Err() != nil {
		return result, classifySetupError(ctx, errors.Join(err, ctx.Err()), "create container")
	}
	var startOpts client.ContainerStartOptions
	if _, err = s.client.ContainerStart(ctx, created.ID, startOpts); err != nil {
		return exectool.RunResult{}, classifySetupError(ctx, err, "start container")
	}

	return s.collectExecution(ctx, created.ID)
}

type completion struct {
	code     int64
	duration time.Duration
	cleanup  error
}

func (s *Sandbox) collectExecution(ctx context.Context, containerID string) (exectool.RunResult, error) {
	executionCtx, cancelExecution := context.WithCancelCause(ctx)
	defer cancelExecution(nil)
	finished := make(chan completion, 1)
	go func() {
		finished <- s.waitForContainer(executionCtx, containerID, cancelExecution)
	}()
	output := s.collectContainerLogs(executionCtx, containerID, cancelExecution)
	outcome := <-finished
	// Keep the first failure. Cancellation of the sibling operation is secondary.
	primary := context.Cause(executionCtx)
	// Closing a stalled stream can deliver a final transport error after
	// cancellation has already fixed the primary cause.
	if output.failure != nil && !errors.Is(primary, output.failure) {
		primary = errors.Join(primary, output.failure)
	}
	result, err := sandboxfs.FinalizeOrInterrupt(
		ctx,
		primary,
		output.stdout,
		output.stderr,
		int(outcome.code),
		outcome.duration,
	)
	err = sandboxfs.WithCleanupError(err, "docker", "close logs", output.cleanup)
	return result, sandboxfs.WithCleanupError(err, "docker", "stop container", outcome.cleanup)
}

//nolint:nonamedreturns // Deferred cleanup preserves failures while removing partially prepared input.
func (s *Sandbox) materializeWorkspace(
	ctx context.Context,
	req exectool.RunRequest,
	runtime Runtime,
) (path string, runErr error) {
	if err := s.validateInput(req); err != nil {
		return "", err
	}
	workspace, err := os.MkdirTemp(s.workspaceRoot, "toolsy-docker-*")
	if err != nil {
		return "", classifySetupError(ctx, err, "create workspace")
	}

	defer func() {
		if runErr != nil {
			cleanupCtx, cancel := context.WithTimeout(context.Background(), cleanupTimeout)
			defer cancel()
			runErr = sandboxfs.WithCleanupError(
				runErr,
				"docker",
				"remove failed workspace",
				sandboxfs.RemoveWorkspace(cleanupCtx, workspace),
			)
		}
	}()
	canonicalFiles, err := sandboxfs.CanonicalizeFiles(req.Files, runtime.ScriptName)
	if err != nil {
		return "", classifySetupError(ctx, err, "validate files")
	}

	if err = sandboxfs.WriteWorkspace(workspace, canonicalFiles); err != nil {
		return "", classifySetupError(ctx, err, "materialize files")
	}
	if err = sandboxfs.WriteFile(workspace, runtime.ScriptName, []byte(req.Code)); err != nil {
		return "", classifySetupError(ctx, err, "write script")
	}

	if ctx.Err() != nil {
		return "", classifySetupError(ctx, ctx.Err(), "prepare workspace")
	}
	rootFS, err := os.OpenRoot(workspace)
	if err != nil {
		return "", err
	}
	defer func() { runErr = sandboxfs.WithCleanupError(runErr, "docker", "close workspace root", rootFS.Close()) }()
	if err := filepath.Walk(workspace, func(path string, info os.FileInfo, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		const readableFileMode = 0o444
		mode := os.FileMode(readableFileMode)
		if info.IsDir() {
			mode = 0o755
		}
		rel, err := filepath.Rel(workspace, path)
		if err != nil {
			return err
		}
		return rootFS.Chmod(rel, mode)
	}); err != nil {
		return "", err
	}
	return workspace, nil
}

// Closing either channel does not invalidate a buffered message on the other.
// The caller retains any still-open channels for cleanup on interruption.
type terminal struct {
	code int64
	err  error
}

func receiveWait(ctx context.Context, wait *client.ContainerWaitResult) (terminal, error) {
	for wait.Result != nil || wait.Error != nil {
		select {
		case status, open := <-wait.Result:
			if !open {
				wait.Result = nil
				continue
			}
			if status.Error != nil {
				return terminal{code: 0, err: fmt.Errorf("wait response: %s", status.Error.Message)}, nil
			}
			return terminal{code: status.StatusCode, err: nil}, nil
		case err, open := <-wait.Error:
			if !open {
				wait.Error = nil
				continue
			}
			if err == nil {
				return terminal{}, errors.New("empty wait error")
			}
			return terminal{code: 0, err: err}, nil
		case <-ctx.Done():
			return terminal{}, ctx.Err()
		}
	}
	return terminal{}, errors.New("missing wait response")
}

func (s *Sandbox) waitForContainer(ctx context.Context, id string, fail context.CancelCauseFunc) completion {
	wait := s.client.ContainerWait(ctx, id, client.ContainerWaitOptions{Condition: container.WaitConditionNotRunning})
	start := time.Now()
	message, err := receiveWait(ctx, &wait)
	if err == nil && message.err == nil {
		return completion{code: message.code, duration: time.Since(start), cleanup: nil}
	}
	if ctx.Err() != nil || toolsy.IsContextInterrupt(message.err) {
		primary := ctx.Err()
		if primary == nil {
			primary = message.err
		}
		if errors.Is(primary, context.DeadlineExceeded) {
			primary = exectool.ErrTimeout
		}
		var pending *client.ContainerWaitResult
		if err != nil {
			pending = &wait
		}
		// Release the logs reader and publish the cause before waiting for kill.
		fail(primary)
		return completion{code: 0, duration: 0, cleanup: s.stopContainer(id, pending)}
	}
	fail(fmt.Errorf("%w: wait container: %w", exectool.ErrSandboxFailure, errors.Join(err, message.err)))
	return completion{}
}

// Moby sends status on an unbuffered channel. Drain it concurrently with kill,
// so a slow kill cannot consume the time available to receive the status.
func (s *Sandbox) stopContainer(id string, pending *client.ContainerWaitResult) error {
	ctx, cancel := context.WithTimeout(context.Background(), cleanupTimeout)
	defer cancel()
	kill := func() error {
		_, err := s.client.ContainerKill(ctx, id, client.ContainerKillOptions{Signal: "SIGKILL"})
		return err
	}
	if pending == nil {
		return kill()
	}
	killed := make(chan error, 1)
	go func() { killed <- kill() }()
	_, err := receiveWait(ctx, pending)
	if errors.Is(err, context.DeadlineExceeded) {
		// Check each channel separately. A closed sibling must not mask
		// a terminal message ready at the deadline.
		select {
		case _, ok := <-pending.Result:
			if ok {
				return <-killed
			}
		default:
		}
		select {
		case waitErr := <-pending.Error:
			if waitErr != nil {
				return <-killed
			}
		default:
		}
	}
	return errors.Join(<-killed, err)
}

type transcript struct {
	stdout, stderr *sandboxfs.CappedBuffer
	failure        error
	cleanup        error
}

func (s *Sandbox) collectContainerLogs(
	ctx context.Context,
	containerID string,
	fail context.CancelCauseFunc,
) transcript {
	var output transcript
	if ctxErr := ctx.Err(); ctxErr != nil {
		fail(collectionFailure(ctxErr))
		return output
	}
	logsCtx, logsCancel := context.WithTimeout(ctx, s.policy.LogTimeout)
	defer logsCancel()
	var opts client.ContainerLogsOptions
	opts.ShowStdout, opts.ShowStderr, opts.Follow = true, true, true
	logs, err := s.client.ContainerLogs(logsCtx, containerID, opts)
	if err != nil {
		output.failure = collectionFailure(err)
		fail(output.failure)
		return output
	}
	if logs == nil {
		fail(collectionFailure(errors.New("missing log stream")))
		return output
	}
	closeLogs := sync.OnceValue(logs.Close)
	stopClose := context.AfterFunc(logsCtx, func() {
		fail(collectionFailure(logsCtx.Err()))
		_ = closeLogs()
	})
	output.stdout = sandboxfs.NewCappedBuffer("container stdout", s.policy.OutputBytes)
	output.stderr = sandboxfs.NewCappedBuffer("container stderr", s.policy.OutputBytes)
	demuxErr := demuxLogs(logs, output.stdout, output.stderr)
	stopClose()
	// A later deadline during Close must not replace a completed read or its error.
	if logsCtx.Err() != nil {
		fail(collectionFailure(logsCtx.Err()))
	}
	if demuxErr != nil {
		output.failure = fmt.Errorf("%w: demux logs: %w", exectool.ErrSandboxFailure, demuxErr)
		fail(output.failure)
	}
	output.cleanup = closeLogs()
	return output
}

func encodeEnv(env map[string]string) []string {
	if len(env) == 0 {
		return nil
	}
	out := make([]string, 0, len(env))
	for key, value := range env {
		out = append(out, key+"="+value)
	}
	sort.Strings(out)
	return out
}

// ReadFull and CopyN discard an error that arrives with the last required
// byte. Retain that error for the next frame instead of asking for more data.
type frameReader struct {
	source   io.Reader
	terminal error
}

func (r *frameReader) Read(p []byte) (int, error) {
	if r.terminal != nil {
		return 0, r.terminal
	}
	n, err := r.source.Read(p)
	// A transport timeout is not an execution timeout. Keep it separate
	// from a simultaneous output limit reported by the destination.
	if logInterrupted(err) {
		err = collectionFailure(err)
	}
	r.terminal = err
	return n, err
}

// demuxLogs rejects partial headers/payloads: Docker's StdCopy treats a short final header as EOF.
func demuxLogs(stream io.Reader, stdout, stderr io.Writer) error {
	src := &frameReader{source: stream, terminal: nil}
	err := src.copyFrames(stdout, stderr)
	// Preserve a transport failure even when joined with EOF and a write fails.
	//nolint:errorlint // io.Reader requires bare EOF. errors.Is also matches a joined failure.
	if src.terminal != nil && src.terminal != io.EOF && !errors.Is(err, src.terminal) {
		return errors.Join(err, src.terminal)
	}
	return err
}

func (r *frameReader) copyFrames(stdout, stderr io.Writer) error {
	var header [8]byte
	for {
		n, err := io.ReadFull(r, header[:])
		if err == io.EOF && n == 0 {
			return nil
		}
		if err != nil {
			return fmt.Errorf("incomplete log frame: %w", err)
		}
		if header[1] != 0 || header[2] != 0 || header[3] != 0 {
			return errors.New("invalid log frame padding")
		}
		var dst io.Writer
		switch header[0] {
		case 1:
			dst = stdout
		case 2:
			dst = stderr
		default:
			return fmt.Errorf("invalid log stream %d", header[0])
		}
		size := int64(binary.BigEndian.Uint32(header[4:]))
		if _, err := io.CopyN(dst, r, size); err != nil {
			return fmt.Errorf("incomplete log payload: %w", err)
		}
	}
}

func daemonSeccomp(options []string) bool {
	found := false
	for _, option := range options {
		if !strings.HasPrefix(option, "name=seccomp") {
			continue
		}
		if found || option != "name=seccomp,profile=builtin" {
			return false
		}
		found = true
	}
	return found
}

func logInterrupted(err error) bool {
	return toolsy.IsContextInterrupt(err) || errors.Is(err, exectool.ErrTimeout)
}

// Preserve independent transport causes for [errors.Is] without exposing a
// transport cancellation as an execution interruption through Unwrap.
type interruptedStreamError struct{ cause error }

func (e *interruptedStreamError) Error() string { return e.cause.Error() }

func (e *interruptedStreamError) Is(target error) bool {
	return !logInterrupted(target) && errors.Is(e.cause, target)
}

func collectionFailure(err error) error {
	if logInterrupted(err) {
		return fmt.Errorf(
			"%w: log collection interrupted: %w",
			exectool.ErrSandboxFailure,
			&interruptedStreamError{cause: err},
		)
	}
	return fmt.Errorf("%w: log collection: %w", exectool.ErrSandboxFailure, err)
}

func (s *Sandbox) validateInput(req exectool.RunRequest) error {
	if len(req.Files) > s.policy.MaxFiles {
		return fmt.Errorf("%w: workspace file count limit", exectool.ErrSandboxFailure)
	}
	total := len(req.Code)
	for name, data := range req.Files {
		if len(name) > s.policy.InputBytes-total {
			return fmt.Errorf("%w: workspace input limit", exectool.ErrSandboxFailure)
		}
		total += len(name)
		if len(data) > s.policy.InputBytes-total {
			return fmt.Errorf("%w: workspace input limit", exectool.ErrSandboxFailure)
		}
		total += len(data)
	}
	if total > s.policy.InputBytes {
		return fmt.Errorf("%w: workspace input limit", exectool.ErrSandboxFailure)
	}
	return nil
}

// Reservation returns the configured per-run cost for an exectool.Budget.
// It remains an estimate when development mode runs without cgroups.
func (s *Sandbox) Reservation() exectool.Resources {
	return exectool.Resources{MemoryBytes: s.policy.MemoryBytes, CPUQuota: s.policy.CPUQuota, PIDs: s.policy.PIDs}
}
