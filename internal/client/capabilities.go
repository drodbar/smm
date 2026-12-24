package client

import "time"

// Capabilities are the provider gaps the UI must know before offering an
// action. The zero value is the most conservative provider.
type Capabilities struct {
	DestroyVersion bool
	// DeleteRecoveryDays is how long a deleted secret stays recoverable;
	// zero means DeleteSecret is immediate and irreversible.
	DeleteRecoveryDays int
	// ListingStaleness is how long Secrets may keep missing a create or
	// delete; zero means the listing is read-your-writes.
	ListingStaleness time.Duration
}
