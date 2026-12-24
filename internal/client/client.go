package client

// SecretRef is the provider's own identifier for a secret (resource name, ARN,
// file path), handed out as SecretInfo.FullPath.
type SecretRef string

// VersionID is the provider's own identifier for a secret version.
type VersionID string

// Client is the secret store port. Refs and version IDs are opaque: callers pass
// back what the Client handed out, verbatim, and never parse or build them.
// GetSecretVersions returns versions in provider-defined order; Version.Current
// marks the one GetSecret reads.
type Client interface {
	Secrets() ([]SecretInfo, error)
	SearchInSecrets(query string) ([]SecretInfo, error)
	GetSecretInfo(ref SecretRef) (SecretInfo, error)
	CreateSecret(name string) error
	DeleteSecret(ref SecretRef) error
	GetSecretVersions(ref SecretRef) ([]Version, error)
	GetSecret(ref SecretRef) ([]byte, error)
	GetSecretVersion(ref SecretRef, id VersionID) ([]byte, error)
	AddSecretVersion(ref SecretRef, payload []byte) error
	DestroySecretVersion(ref SecretRef, id VersionID) error
}
