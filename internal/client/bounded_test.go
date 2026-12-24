package client

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type recordingClient struct {
	remaining map[string]time.Duration
	cancelled map[string]bool
	closes    int
}

func newRecordingClient() *recordingClient {
	return &recordingClient{remaining: map[string]time.Duration{}, cancelled: map[string]bool{}}
}

func (r *recordingClient) record(ctx context.Context, call string) {
	if deadline, ok := ctx.Deadline(); ok {
		r.remaining[call] = time.Until(deadline)
	}
	r.cancelled[call] = ctx.Err() != nil
}

func (r *recordingClient) Capabilities() Capabilities {
	return Capabilities{DeleteRecoveryDays: 7}
}

func (r *recordingClient) Close() error {
	r.closes++
	return nil
}

func (r *recordingClient) Secrets(ctx context.Context) ([]SecretInfo, error) {
	r.record(ctx, "Secrets")
	return nil, nil
}

func (r *recordingClient) GetSecretInfo(ctx context.Context, ref SecretRef) (SecretInfo, error) {
	r.record(ctx, "GetSecretInfo")
	return SecretInfo{}, nil
}

func (r *recordingClient) SearchInSecrets(ctx context.Context, query string) ([]SecretInfo, error) {
	r.record(ctx, "SearchInSecrets")
	return nil, nil
}

func (r *recordingClient) CreateSecret(ctx context.Context, name string) error {
	r.record(ctx, "CreateSecret")
	return nil
}

func (r *recordingClient) DeleteSecret(ctx context.Context, ref SecretRef) error {
	r.record(ctx, "DeleteSecret")
	return nil
}

func (r *recordingClient) GetSecretVersions(ctx context.Context, ref SecretRef) ([]Version, error) {
	r.record(ctx, "GetSecretVersions")
	return nil, nil
}

func (r *recordingClient) GetSecret(ctx context.Context, ref SecretRef) ([]byte, error) {
	r.record(ctx, "GetSecret")
	return nil, nil
}

func (r *recordingClient) GetSecretVersion(ctx context.Context, ref SecretRef, id VersionID) ([]byte, error) {
	r.record(ctx, "GetSecretVersion")
	return nil, nil
}

func (r *recordingClient) AddSecretVersion(ctx context.Context, ref SecretRef, payload []byte) error {
	r.record(ctx, "AddSecretVersion")
	return nil
}

func (r *recordingClient) DestroySecretVersion(ctx context.Context, ref SecretRef, id VersionID) error {
	r.record(ctx, "DestroySecretVersion")
	return nil
}

const providerCalls = 10

func callEveryMethod(ctx context.Context, c Client) {
	c.Secrets(ctx)
	c.SearchInSecrets(ctx, "query")
	c.GetSecretInfo(ctx, "ref")
	c.CreateSecret(ctx, "name")
	c.DeleteSecret(ctx, "ref")
	c.GetSecretVersions(ctx, "ref")
	c.GetSecret(ctx, "ref")
	c.GetSecretVersion(ctx, "ref", "1")
	c.AddSecretVersion(ctx, "ref", nil)
	c.DestroySecretVersion(ctx, "ref", "1")
}

func TestBounded_GivesEveryCallADeadline(t *testing.T) {
	inner := newRecordingClient()

	callEveryMethod(context.Background(), Bounded(inner, time.Minute))

	require.Len(t, inner.remaining, providerCalls, "calls that reached the adapter without a deadline")
	for call, remaining := range inner.remaining {
		assert.Greater(t, remaining, time.Duration(0), call)
		assert.LessOrEqual(t, remaining, time.Minute, call)
	}
}

func TestBounded_KeepsTheCallersCancellation(t *testing.T) {
	inner := newRecordingClient()
	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	callEveryMethod(ctx, Bounded(inner, time.Minute))

	require.Len(t, inner.cancelled, providerCalls)
	for call, cancelled := range inner.cancelled {
		assert.True(t, cancelled, call)
	}
}

func TestBounded_ForwardsCapabilitiesAndClose(t *testing.T) {
	inner := newRecordingClient()
	bounded := Bounded(inner, time.Minute)

	assert.Equal(t, inner.Capabilities(), bounded.Capabilities())
	require.NoError(t, bounded.Close())
	assert.Equal(t, 1, inner.closes)
}
