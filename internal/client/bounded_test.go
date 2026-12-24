package client

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type contextProbe struct {
	FakeClient
	remaining time.Duration
	cancelled bool
	closes    int
}

func (p *contextProbe) Secrets(ctx context.Context) ([]SecretInfo, error) {
	if deadline, ok := ctx.Deadline(); ok {
		p.remaining = time.Until(deadline)
	}
	p.cancelled = ctx.Err() != nil
	return nil, nil
}

func (p *contextProbe) Close() error {
	p.closes++
	return nil
}

func TestBounded_GivesTheCallADeadline(t *testing.T) {
	inner := &contextProbe{}

	_, err := Bounded(inner, time.Minute).Secrets(context.Background())

	require.NoError(t, err)
	assert.Greater(t, inner.remaining, time.Duration(0))
	assert.LessOrEqual(t, inner.remaining, time.Minute)
}

func TestBounded_KeepsTheCallersCancellation(t *testing.T) {
	inner := &contextProbe{}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	_, _ = Bounded(inner, time.Minute).Secrets(ctx)

	assert.True(t, inner.cancelled)
}

func TestBounded_ForwardsCapabilitiesAndClose(t *testing.T) {
	inner := &contextProbe{}
	bounded := Bounded(inner, time.Minute)

	assert.Equal(t, inner.Capabilities(), bounded.Capabilities())
	require.NoError(t, bounded.Close())
	assert.Equal(t, 1, inner.closes)
}
