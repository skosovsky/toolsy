package docker_test

import (
	"testing"

	sdk "github.com/moby/moby/client"
	"github.com/stretchr/testify/require"

	"github.com/skosovsky/toolsy/adapters/sandbox/docker"
)

// Compile the exported port from an external package without a library shim.
var _ docker.Client = (*sdk.Client)(nil)

type customClient struct{ docker.Client }

func TestNewRejectsNilClientOptions(t *testing.T) {
	for _, tc := range []struct {
		name   string
		option docker.Option
	}{
		{"nil", docker.WithClient(nil)},
		{"custom", docker.WithClient((*customClient)(nil))},
		{"native", docker.WithClient((*sdk.Client)(nil))},
		{"option", nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("DOCKER_HOST", "unix:///tmp/unused-toolsy.sock")

			sb, err := docker.New(tc.option)

			require.Error(t, err)
			require.Nil(t, sb)
		})
	}
}
