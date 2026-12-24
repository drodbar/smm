// Package catalog is what the application talks to: one project's secrets on
// top of a provider adapter. It owns everything that is not SDK translation —
// the cached listing, its refresh, and content search — so an adapter only
// implements client.Client.
package catalog

import (
	"bytes"
	"context"
	"slices"
	"sync"
	"sync/atomic"
	"time"

	"smm/internal/client"

	"github.com/rs/zerolog/log"
	"golang.org/x/sync/errgroup"
)

// Well under the per-provider read quotas (AWS GetSecretValue 10,000 TPS, GCP
// access 90,000/min) while keeping a search over hundreds of secrets quick.
// Sources: https://docs.aws.amazon.com/secretsmanager/latest/userguide/reference_limits.html,
// https://cloud.google.com/secret-manager/quotas
const searchConcurrency = 8

type provider = client.Client

var _ client.Client = (*Catalog)(nil)

// Catalog serves the secret listing from memory after the first fetch. Value
// and version calls go straight to the provider.
type Catalog struct {
	provider

	mu      sync.Mutex
	secrets []client.SecretInfo
	listed  bool

	// Writes the provider's listing may not reflect yet, re-applied to every
	// fetch so a lagging listing cannot undo them.
	fetches int
	recent  []write
	now     func() time.Time
}

// write is a create, or a delete when created is nil.
type write struct {
	ref     client.SecretRef
	created *client.SecretInfo
	// The listing lags a write until the provider's staleness has passed, and
	// in any case while a fetch that may have started before it is in flight.
	stale time.Time
}

func New(p client.Client) *Catalog {
	return &Catalog{provider: p, now: time.Now}
}

func (c *Catalog) Secrets(ctx context.Context) ([]client.SecretInfo, error) {
	c.mu.Lock()
	if c.listed {
		defer c.mu.Unlock()
		return slices.Clone(c.secrets), nil
	}
	c.mu.Unlock()
	if err := c.Refresh(ctx); err != nil {
		return nil, err
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	return slices.Clone(c.secrets), nil
}

// Refresh replaces the listing with the provider's. On error the previous
// listing is kept. The provider is called without holding the lock, so other
// calls are not held up by a slow listing.
func (c *Catalog) Refresh(ctx context.Context) error {
	c.mu.Lock()
	c.forgetReflectedWrites()
	c.fetches++
	c.mu.Unlock()

	secrets, err := c.provider.Secrets(ctx)

	c.mu.Lock()
	defer c.mu.Unlock()
	if err == nil {
		for _, w := range c.recent {
			if w.created == nil {
				secrets = withoutRef(secrets, w.ref)
			} else if !slices.ContainsFunc(secrets, func(secret client.SecretInfo) bool { return secret.FullPath == w.ref }) {
				secrets = append(secrets, *w.created)
			}
		}
		c.secrets, c.listed = secrets, true
	}
	c.fetches--
	c.forgetReflectedWrites()
	return err
}

func (c *Catalog) forgetReflectedWrites() {
	if c.fetches > 0 {
		return
	}
	now := c.now()
	c.recent = slices.DeleteFunc(c.recent, func(w write) bool { return !w.stale.After(now) })
}

func (c *Catalog) remember(ref client.SecretRef, created *client.SecretInfo) {
	c.recent = slices.DeleteFunc(c.recent, func(w write) bool { return w.ref == ref })
	c.recent = append(c.recent, write{ref, created, c.now().Add(c.provider.Capabilities().ListingStaleness)})
}

func withoutRef(secrets []client.SecretInfo, ref client.SecretRef) []client.SecretInfo {
	return slices.DeleteFunc(secrets, func(secret client.SecretInfo) bool {
		return secret.FullPath == ref
	})
}

// GetSecretInfo falls back to the provider for refs the listing does not hold,
// such as a secret created elsewhere since the last refresh.
func (c *Catalog) GetSecretInfo(ctx context.Context, ref client.SecretRef) (client.SecretInfo, error) {
	c.mu.Lock()
	i := slices.IndexFunc(c.secrets, func(secret client.SecretInfo) bool { return secret.FullPath == ref })
	if i >= 0 {
		defer c.mu.Unlock()
		return c.secrets[i], nil
	}
	c.mu.Unlock()
	return c.provider.GetSecretInfo(ctx, ref)
}

// CreateSecret and DeleteSecret patch the listing instead of refetching it:
// provider listings are eventually consistent (Capabilities.ListingStaleness),
// so a refetch could undo what the user just did.
func (c *Catalog) CreateSecret(ctx context.Context, name string) (client.SecretInfo, error) {
	created, err := c.provider.CreateSecret(ctx, name)
	if err != nil {
		return client.SecretInfo{}, err
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.listed {
		c.secrets = append(c.secrets, created)
	}
	c.remember(created.FullPath, &created)
	return created, nil
}

func (c *Catalog) DeleteSecret(ctx context.Context, ref client.SecretRef) error {
	if err := c.provider.DeleteSecret(ctx, ref); err != nil {
		return err
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	c.secrets = withoutRef(c.secrets, ref)
	c.remember(ref, nil)
	return nil
}

// Search returns the secrets whose current value contains query, in listing
// order, and how many could not be read and so are missing from the result.
func (c *Catalog) Search(ctx context.Context, query string) (matches []client.SecretInfo, unreadable int, err error) {
	secrets, err := c.Secrets(ctx)
	if err != nil {
		return nil, 0, err
	}

	needle := []byte(query)
	matched := make([]bool, len(secrets))
	var failed atomic.Int64
	var readers errgroup.Group
	readers.SetLimit(searchConcurrency)
	for i, secret := range secrets {
		readers.Go(func() error {
			value, err := c.provider.GetSecret(ctx, secret.FullPath)
			if err != nil {
				log.Error().Err(err).Str("secret", string(secret.FullPath)).Msg("failed to read secret during search")
				failed.Add(1)
				return nil
			}
			matched[i] = bytes.Contains(value, needle)
			return nil
		})
	}
	_ = readers.Wait()

	for i, secret := range secrets {
		if matched[i] {
			matches = append(matches, secret)
		}
	}
	return matches, int(failed.Load()), nil
}
