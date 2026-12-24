package client

import (
	"context"
	"time"
)

var _ Client = bounded{}

type bounded struct {
	inner   Client
	timeout time.Duration
}

// Bounded gives every provider call on inner a deadline of at most timeout, on
// top of whatever cancellation the caller's context already carries.
func Bounded(inner Client, timeout time.Duration) Client {
	return bounded{inner: inner, timeout: timeout}
}

func (b bounded) Capabilities() Capabilities {
	return b.inner.Capabilities()
}

func (b bounded) Close() error {
	return b.inner.Close()
}

func (b bounded) Secrets(ctx context.Context) ([]SecretInfo, error) {
	ctx, cancel := context.WithTimeout(ctx, b.timeout)
	defer cancel()
	return b.inner.Secrets(ctx)
}

func (b bounded) GetSecretInfo(ctx context.Context, ref SecretRef) (SecretInfo, error) {
	ctx, cancel := context.WithTimeout(ctx, b.timeout)
	defer cancel()
	return b.inner.GetSecretInfo(ctx, ref)
}

func (b bounded) SearchInSecrets(ctx context.Context, query string) ([]SecretInfo, error) {
	ctx, cancel := context.WithTimeout(ctx, b.timeout)
	defer cancel()
	return b.inner.SearchInSecrets(ctx, query)
}

func (b bounded) CreateSecret(ctx context.Context, name string) error {
	ctx, cancel := context.WithTimeout(ctx, b.timeout)
	defer cancel()
	return b.inner.CreateSecret(ctx, name)
}

func (b bounded) DeleteSecret(ctx context.Context, ref SecretRef) error {
	ctx, cancel := context.WithTimeout(ctx, b.timeout)
	defer cancel()
	return b.inner.DeleteSecret(ctx, ref)
}

func (b bounded) GetSecretVersions(ctx context.Context, ref SecretRef) ([]Version, error) {
	ctx, cancel := context.WithTimeout(ctx, b.timeout)
	defer cancel()
	return b.inner.GetSecretVersions(ctx, ref)
}

func (b bounded) GetSecret(ctx context.Context, ref SecretRef) ([]byte, error) {
	ctx, cancel := context.WithTimeout(ctx, b.timeout)
	defer cancel()
	return b.inner.GetSecret(ctx, ref)
}

func (b bounded) GetSecretVersion(ctx context.Context, ref SecretRef, id VersionID) ([]byte, error) {
	ctx, cancel := context.WithTimeout(ctx, b.timeout)
	defer cancel()
	return b.inner.GetSecretVersion(ctx, ref, id)
}

func (b bounded) AddSecretVersion(ctx context.Context, ref SecretRef, payload []byte) error {
	ctx, cancel := context.WithTimeout(ctx, b.timeout)
	defer cancel()
	return b.inner.AddSecretVersion(ctx, ref, payload)
}

func (b bounded) DestroySecretVersion(ctx context.Context, ref SecretRef, id VersionID) error {
	ctx, cancel := context.WithTimeout(ctx, b.timeout)
	defer cancel()
	return b.inner.DestroySecretVersion(ctx, ref, id)
}
