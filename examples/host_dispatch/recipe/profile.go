package recipe

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/skosovsky/toolsy"
)

// Profile binds the trusted request to the prepared invocation, never model text.
// Identity returns authenticated subject and scope text plus a stable nonempty
// binary activity key. The host must include every distinguishing part of A,
// including private fields. The clock and store are host-owned.
func Profile[S, C any, A comparable](
	store toolsy.OperationStore,
	codec toolsy.ResultCodec,
	issuer string,
	clock func() time.Time,
	identity func(S, C, A) (string, string, string, error),
) (*toolsy.OperationProfile, error) {
	if identity == nil {
		return nil, errors.New("host dispatch: identity mapper required")
	}
	return toolsy.NewOperationProfile(toolsy.OperationProfileConfig{
		Store: store, Codec: codec, Issuer: issuer, Clock: clock, Lease: time.Minute,
		Prepare: func(ctx context.Context, p toolsy.PreparedCall) (toolsy.OperationIntent, error) {
			r, ok := CurrentRequest[S, C, A](ctx)
			if !ok {
				return toolsy.OperationIntent{}, errors.New("host dispatch: trusted request missing")
			}
			typed, err := toolsy.TypedContext[S, C](p.Context)
			if err != nil {
				return toolsy.OperationIntent{}, err
			}
			subject, scope, activity, err := identity(typed.Subject, typed.Scope, r.ActivityIdentity)
			if err != nil {
				return toolsy.OperationIntent{}, err
			}
			if activity == "" {
				return toolsy.OperationIntent{}, errors.New("host dispatch: activity key required")
			}
			dependency, err := json.Marshal(struct {
				Dependency []byte `json:"dependency"`
				Activity   []byte `json:"activity"`
			}{[]byte(r.DependencyFingerprint), []byte(activity)})
			if err != nil {
				return toolsy.OperationIntent{}, err
			}
			return toolsy.OperationIntent{
				Namespace:         "host-dispatch",
				Subject:           subject,
				Scope:             scope,
				OperationID:       r.OperationID,
				AttemptID:         r.AttemptID,
				GrantID:           r.GrantID,
				PolicyFingerprint: r.PolicyFingerprint,
				CanonicalDigest:   string(dependency),
				CanonicalRules:    "host-dispatch.activity.v2",
				DownstreamKey:     r.OperationID,
				DisplayJSON:       p.Input.ArgsJSON,
			}, nil
		},
	})
}
