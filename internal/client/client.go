package client

import "context"

// SecretRef is the provider's own identifier for a secret (resource name, ARN,
// file path), handed out as SecretInfo.FullPath.
type SecretRef string

// VersionID is the provider's own identifier for a secret version.
type VersionID string

// Client is the secret store port. Refs and version IDs are opaque: callers pass
// back what the Client handed out, verbatim, and never parse or build them.
// GetSecretVersions returns versions in provider-defined order; Version.Current
// marks the one GetSecret reads. Operations outside Capabilities fail with
// errors.ErrUnsupported. Close releases the adapter's resources; the Client
// must not be used afterwards.
//
// Adapters are stateless SDK translation: every call hits the provider.
type Client interface {
	Capabilities() Capabilities
	Secrets(ctx context.Context) ([]SecretInfo, error)
	SearchInSecrets(ctx context.Context, query string) ([]SecretInfo, error)
	GetSecretInfo(ctx context.Context, ref SecretRef) (SecretInfo, error)
	CreateSecret(ctx context.Context, name string) error
	DeleteSecret(ctx context.Context, ref SecretRef) error
	GetSecretVersions(ctx context.Context, ref SecretRef) ([]Version, error)
	GetSecret(ctx context.Context, ref SecretRef) ([]byte, error)
	GetSecretVersion(ctx context.Context, ref SecretRef, id VersionID) ([]byte, error)
	AddSecretVersion(ctx context.Context, ref SecretRef, payload []byte) error
	DestroySecretVersion(ctx context.Context, ref SecretRef, id VersionID) error
	Close() error
}
