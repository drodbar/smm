package catalog

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"smm/internal/client"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// fakeProvider implements only the calls the catalog adds behaviour to; the
// embedded nil Client makes any other call panic.
type fakeProvider struct {
	client.Client

	mu      sync.Mutex
	listing []client.SecretInfo
	lists   int
	listErr error

	values     map[client.SecretRef]string
	readDelay  time.Duration
	inFlight   atomic.Int64
	maxFlight  atomic.Int64
	mutateErr  error
	deleteSeen []client.SecretRef
	infoCalls  int
	staleness  time.Duration
}

func (f *fakeProvider) Capabilities() client.Capabilities {
	return client.Capabilities{ListingStaleness: f.staleness}
}

var ctx = context.Background()

func secret(name string) client.SecretInfo {
	return client.SecretInfo{Name: name, FullPath: client.SecretRef("ref/" + name)}
}

func (f *fakeProvider) Secrets(_ context.Context) ([]client.SecretInfo, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.lists++
	return append([]client.SecretInfo(nil), f.listing...), f.listErr
}

func (f *fakeProvider) GetSecretInfo(_ context.Context, ref client.SecretRef) (client.SecretInfo, error) {
	f.infoCalls++
	return client.SecretInfo{Name: "from provider", FullPath: ref}, nil
}

func (f *fakeProvider) CreateSecret(_ context.Context, name string) (client.SecretInfo, error) {
	return secret(name), f.mutateErr
}

func (f *fakeProvider) DeleteSecret(_ context.Context, ref client.SecretRef) error {
	f.deleteSeen = append(f.deleteSeen, ref)
	return f.mutateErr
}

func (f *fakeProvider) GetSecret(_ context.Context, ref client.SecretRef) ([]byte, error) {
	now := f.inFlight.Add(1)
	defer f.inFlight.Add(-1)
	for {
		seen := f.maxFlight.Load()
		if now <= seen || f.maxFlight.CompareAndSwap(seen, now) {
			break
		}
	}
	time.Sleep(f.readDelay)

	value, ok := f.values[ref]
	if !ok {
		return nil, fmt.Errorf("no access to %s", ref)
	}
	return []byte(value), nil
}

func names(secrets []client.SecretInfo) []string {
	out := []string{}
	for _, s := range secrets {
		out = append(out, s.Name)
	}
	return out
}

func listedNames(t *testing.T, c *Catalog) []string {
	t.Helper()
	secrets, err := c.Secrets(ctx)
	require.NoError(t, err)
	return names(secrets)
}

func TestSecretsListsTheProviderOnceUntilRefreshed(t *testing.T) {
	provider := &fakeProvider{listing: []client.SecretInfo{secret("a")}}
	c := New(provider)

	assert.Equal(t, []string{"a"}, listedNames(t, c))
	provider.listing = []client.SecretInfo{secret("a"), secret("b")}
	assert.Equal(t, []string{"a"}, listedNames(t, c))
	assert.Equal(t, 1, provider.lists)

	require.NoError(t, c.Refresh(ctx))
	assert.Equal(t, []string{"a", "b"}, listedNames(t, c))
	assert.Equal(t, 2, provider.lists)
}

func TestAnEmptyListingIsCachedToo(t *testing.T) {
	provider := &fakeProvider{}
	c := New(provider)

	listedNames(t, c)
	listedNames(t, c)

	assert.Equal(t, 1, provider.lists)
}

func TestAFailedRefreshKeepsThePreviousListing(t *testing.T) {
	provider := &fakeProvider{listing: []client.SecretInfo{secret("a")}}
	c := New(provider)
	listedNames(t, c)

	provider.listErr = errors.New("throttled")
	assert.EqualError(t, c.Refresh(ctx), "throttled")

	assert.Equal(t, []string{"a"}, listedNames(t, c))
}

func TestAFailedFirstListingIsRetried(t *testing.T) {
	provider := &fakeProvider{listing: []client.SecretInfo{secret("a")}, listErr: errors.New("offline")}
	c := New(provider)

	_, err := c.Secrets(ctx)
	assert.EqualError(t, err, "offline")

	provider.listErr = nil
	assert.Equal(t, []string{"a"}, listedNames(t, c))
}

func TestCreateAndDeletePatchTheListingWithoutRelisting(t *testing.T) {
	provider := &fakeProvider{listing: []client.SecretInfo{secret("a"), secret("b")}}
	c := New(provider)
	listedNames(t, c)

	_, err := c.CreateSecret(ctx, "c")
	require.NoError(t, err)
	assert.Equal(t, []string{"a", "b", "c"}, listedNames(t, c))

	require.NoError(t, c.DeleteSecret(ctx, "ref/a"))
	assert.Equal(t, []string{"b", "c"}, listedNames(t, c))

	assert.Equal(t, []client.SecretRef{"ref/a"}, provider.deleteSeen)
	assert.Equal(t, 1, provider.lists, "the provider's listing may lag the change, so it must not be re-read")
}

func TestFailedMutationsLeaveTheListingAlone(t *testing.T) {
	provider := &fakeProvider{listing: []client.SecretInfo{secret("a")}, mutateErr: errors.New("denied")}
	c := New(provider)
	listedNames(t, c)

	_, err := c.CreateSecret(ctx, "b")
	assert.EqualError(t, err, "denied")
	assert.EqualError(t, c.DeleteSecret(ctx, "ref/a"), "denied")

	assert.Equal(t, []string{"a"}, listedNames(t, c))
}

func TestCallersCannotCorruptTheListing(t *testing.T) {
	c := New(&fakeProvider{listing: []client.SecretInfo{secret("a")}})

	secrets, err := c.Secrets(ctx)
	require.NoError(t, err)
	secrets[0] = secret("tampered")

	assert.Equal(t, []string{"a"}, listedNames(t, c))
}

func TestGetSecretInfoPrefersTheListing(t *testing.T) {
	provider := &fakeProvider{listing: []client.SecretInfo{secret("a")}}
	c := New(provider)
	listedNames(t, c)

	listed, err := c.GetSecretInfo(ctx, "ref/a")
	require.NoError(t, err)
	assert.Equal(t, "a", listed.Name)
	assert.Zero(t, provider.infoCalls)

	unlisted, err := c.GetSecretInfo(ctx, "ref/elsewhere")
	require.NoError(t, err)
	assert.Equal(t, "from provider", unlisted.Name)
	assert.Equal(t, 1, provider.infoCalls)
}

func TestSearchMatchesValuesInListingOrderAndCountsUnreadable(t *testing.T) {
	provider := &fakeProvider{
		listing: []client.SecretInfo{secret("a"), secret("denied"), secret("b"), secret("c")},
		values: map[client.SecretRef]string{
			"ref/a": "DB_HOST=prod",
			"ref/b": "nothing here",
			"ref/c": "API=prod-key",
		},
	}
	c := New(provider)
	listedNames(t, c)

	matches, unreadable, err := c.Search(ctx, "prod")

	require.NoError(t, err)
	assert.Equal(t, []string{"a", "c"}, names(matches))
	assert.Equal(t, 1, unreadable)
	assert.Equal(t, 1, provider.lists, "search must reuse the cached listing")
}

func TestSearchFailsWhenThereIsNoListing(t *testing.T) {
	c := New(&fakeProvider{listErr: errors.New("offline")})

	_, _, err := c.Search(ctx, "x")

	assert.EqualError(t, err, "offline")
}

func TestSearchBoundsConcurrentReads(t *testing.T) {
	provider := &fakeProvider{values: map[client.SecretRef]string{}, readDelay: 2 * time.Millisecond}
	for i := range searchConcurrency * 10 {
		s := secret(fmt.Sprint(i))
		provider.listing = append(provider.listing, s)
		provider.values[s.FullPath] = "needle"
	}

	matches, unreadable, err := New(provider).Search(ctx, "needle")

	require.NoError(t, err)
	assert.Len(t, matches, len(provider.listing))
	assert.Zero(t, unreadable)
	assert.LessOrEqual(t, provider.maxFlight.Load(), int64(searchConcurrency))
	assert.Greater(t, provider.maxFlight.Load(), int64(1), "reads should overlap")
}

type blockingProvider struct {
	*fakeProvider
	started chan struct{}
	release chan struct{}
}

func (b *blockingProvider) Secrets(ctx context.Context) ([]client.SecretInfo, error) {
	close(b.started)
	<-b.release
	return b.fakeProvider.Secrets(ctx)
}

func TestAnInFlightFetchDoesNotHoldUpOtherCalls(t *testing.T) {
	inner := &fakeProvider{listing: []client.SecretInfo{secret("a")}}
	c := New(inner)
	listedNames(t, c)
	provider := &blockingProvider{fakeProvider: inner, started: make(chan struct{}), release: make(chan struct{})}
	c.provider = provider

	refreshed := make(chan error)
	go func() { refreshed <- c.Refresh(ctx) }()
	<-provider.started

	answered := make(chan struct{})
	go func() {
		defer close(answered)
		info, err := c.GetSecretInfo(ctx, "ref/a")
		assert.NoError(t, err)
		assert.Equal(t, "a", info.Name)
		_, err = c.CreateSecret(ctx, "b")
		assert.NoError(t, err)
	}()
	select {
	case <-answered:
	case <-time.After(time.Second):
		t.Fatal("calls waited on the in-flight fetch")
	}

	close(provider.release)
	require.NoError(t, <-refreshed)
}

func TestWritesDuringAnInFlightFetchSurviveItsLaggingListing(t *testing.T) {
	inner := &fakeProvider{listing: []client.SecretInfo{secret("a"), secret("b")}}
	c := New(inner)
	listedNames(t, c)
	provider := &blockingProvider{fakeProvider: inner, started: make(chan struct{}), release: make(chan struct{})}
	c.provider = provider

	refreshed := make(chan error)
	go func() { refreshed <- c.Refresh(ctx) }()
	<-provider.started

	_, err := c.CreateSecret(ctx, "c")
	require.NoError(t, err)
	require.NoError(t, c.DeleteSecret(ctx, "ref/a"))

	close(provider.release)
	require.NoError(t, <-refreshed)

	assert.Equal(t, []string{"b", "c"}, listedNames(t, c))
}

func laggingCatalog(provider *fakeProvider) (*Catalog, *time.Time) {
	provider.staleness = 5 * time.Minute
	c := New(provider)
	now := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	c.now = func() time.Time { return now }
	return c, &now
}

func TestWritesSurviveRefreshesWhileTheProviderListingIsStale(t *testing.T) {
	provider := &fakeProvider{listing: []client.SecretInfo{secret("a"), secret("b")}}
	c, now := laggingCatalog(provider)
	listedNames(t, c)
	_, err := c.CreateSecret(ctx, "c")
	require.NoError(t, err)
	require.NoError(t, c.DeleteSecret(ctx, "ref/a"))

	*now = now.Add(4 * time.Minute)
	require.NoError(t, c.Refresh(ctx))
	require.NoError(t, c.Refresh(ctx))

	assert.Equal(t, []string{"b", "c"}, listedNames(t, c))
}

func TestTheProviderListingIsTrustedAgainOnceItsStalenessHasPassed(t *testing.T) {
	provider := &fakeProvider{listing: []client.SecretInfo{secret("a"), secret("b")}}
	c, now := laggingCatalog(provider)
	listedNames(t, c)
	_, err := c.CreateSecret(ctx, "c")
	require.NoError(t, err)
	require.NoError(t, c.DeleteSecret(ctx, "ref/a"))

	*now = now.Add(5 * time.Minute)
	require.NoError(t, c.Refresh(ctx))

	assert.Equal(t, []string{"a", "b"}, listedNames(t, c), "a restored and c deleted elsewhere must show")
}

func TestAStaleWriteYieldsToTheListingOnceItCatchesUp(t *testing.T) {
	provider := &fakeProvider{listing: []client.SecretInfo{secret("a")}}
	c, _ := laggingCatalog(provider)
	listedNames(t, c)
	_, err := c.CreateSecret(ctx, "b")
	require.NoError(t, err)

	caughtUp := secret("b")
	caughtUp.CreateTime = time.Unix(1, 0)
	provider.listing = []client.SecretInfo{caughtUp, secret("a")}
	require.NoError(t, c.Refresh(ctx))

	secrets, err := c.Secrets(ctx)
	require.NoError(t, err)
	assert.Equal(t, []client.SecretInfo{caughtUp, secret("a")}, secrets)
}

func TestTheLatestWriteToARefWinsWhileStale(t *testing.T) {
	provider := &fakeProvider{listing: []client.SecretInfo{secret("a")}}
	c, _ := laggingCatalog(provider)
	listedNames(t, c)

	require.NoError(t, c.DeleteSecret(ctx, "ref/a"))
	_, err := c.CreateSecret(ctx, "a")
	require.NoError(t, err)
	_, err = c.CreateSecret(ctx, "b")
	require.NoError(t, err)
	require.NoError(t, c.DeleteSecret(ctx, "ref/b"))
	require.NoError(t, c.Refresh(ctx))

	assert.Equal(t, []string{"a"}, listedNames(t, c))
}

func TestAReadYourWritesProviderIsNotSecondGuessed(t *testing.T) {
	provider := &fakeProvider{listing: []client.SecretInfo{secret("a")}}
	c := New(provider)
	listedNames(t, c)
	_, err := c.CreateSecret(ctx, "b")
	require.NoError(t, err)
	require.NoError(t, c.DeleteSecret(ctx, "ref/a"))

	require.NoError(t, c.Refresh(ctx))

	assert.Equal(t, []string{"a"}, listedNames(t, c))
}
