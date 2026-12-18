package main

import (
	"context"
	"errors"

	"github.com/skosovsky/toolsy"
)

// refreshAfterRestore is the host's recovery boundary for a plain, policy-free
// view. The caller binds load to the authenticated subject and workspace, and
// reserves the returned calls in its own durable budget before dispatch.
func refreshAfterRestore(
	ctx context.Context, reg *toolsy.Registry, saved toolsy.SessionCheckpoint,
	load func(context.Context) ([]string, int, error),
) (*toolsy.RegistryView, *toolsy.Session, error) {
	// Check storage integrity. Never advertise or execute the historical view.
	old, err := reg.RestoreView(saved.Binding.View, nil)
	if err != nil {
		return nil, nil, err
	}
	if _, err = old.NewSessionFromCheckpoint(saved); err != nil {
		return nil, nil, err
	}
	names, remaining, err := load(ctx)
	if err != nil {
		return nil, nil, err
	}
	if err = ctx.Err(); err != nil {
		return nil, nil, err
	}
	if remaining <= 0 {
		return nil, nil, errors.New("host call budget exhausted")
	}
	current, err := reg.View(toolsy.RegistryViewSpec{
		ToolNames: names, Owner: saved.Binding.View.Owner, Reason: saved.Binding.View.Reason,
		RequiredToolNames: saved.Binding.View.RequiredToolNames,
	})
	if err != nil {
		return nil, nil, err
	}
	limit := toolsy.WithMaxCalls(remaining)
	var session *toolsy.Session
	if current.Snapshot().ID == old.Snapshot().ID {
		session, err = current.NewSessionFromCheckpoint(saved, limit)
	} else {
		// A changed grant starts a new session. Never rebind old state across scopes.
		session, err = current.NewSession(limit)
	}
	if err != nil {
		return nil, nil, err
	}
	return current, session, nil
}
