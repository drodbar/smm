package client

// Capabilities are the provider gaps the UI must know before offering an
// action. The zero value is the most conservative provider.
type Capabilities struct {
	// DestroyVersion reports whether a single version can be destroyed.
	DestroyVersion bool
	// DeleteRecoveryDays is how long a deleted secret stays recoverable;
	// zero means DeleteSecret is immediate and irreversible.
	DeleteRecoveryDays int
}
