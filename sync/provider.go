package sync

import (
	"context"
	"time"
)

// SyncConfig holds configuration for a sync provider.
type SyncConfig struct {
	ProviderType string            `json:"provider_type"`
	Credentials  map[string]string `json:"credentials"`
	RemotePath   string            `json:"remote_path"`
}

// SyncProvider defines the interface for cloud storage sync providers.
// This interface allows extending sync capabilities to Aliyunpan, Quark, OSS, etc.
type SyncProvider interface {
	// Init initializes the provider with configuration and credentials.
	Init(config *SyncConfig) error

	// Push uploads the encrypted vault data to the cloud storage.
	Push(ctx context.Context, encryptedData []byte) error

	// Pull downloads the encrypted vault data from the cloud storage.
	Pull(ctx context.Context) ([]byte, error)

	// GetRevision gets the latest revision or modified time of the remote vault.
	// Used for conflict resolution and checking for updates.
	GetRevision(ctx context.Context) (time.Time, error)
	
	// GetProviderName returns the human-readable name of the provider.
	GetProviderName() string
}
