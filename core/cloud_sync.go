package core

import (
	"sync"
	"time"
)

type RemoteFileInfo struct {
	Size         int64  `json:"size"`
	LastModified string `json:"lastModified"`
	WebURL       string `json:"webUrl"`
}

// CloudProvider defines the interface for interacting with a cloud storage provider.
type CloudProvider interface {
	// Initialize / Authorize with the provider config
	Authorize(config map[string]string) error

	// UploadVault uploads the encrypted vault data
	UploadVault(vaultData []byte) error

	// DownloadVault downloads the encrypted vault data
	DownloadVault() ([]byte, error)

	// GetFileInfo returns the metadata of the remote vault file
	GetFileInfo() (*RemoteFileInfo, error)

	// GetUserInfo returns the username or email of the authenticated user
	GetUserInfo() (string, error)

	// GetLastModified returns the timestamp of the remote vault file
	GetLastModified() (time.Time, error)
}

type SyncManager struct {
	mu         sync.Mutex
	providers  map[string]CloudProvider
	config     *Config
	configPath string
	vaultPath  string
}

func NewSyncManager(config *Config, configPath string, vaultPath string) *SyncManager {
	sm := &SyncManager{
		config:     config,
		configPath: configPath,
		vaultPath:  vaultPath,
	}
	sm.initProviders()
	return sm
}

// GetProviders returns all configured and authenticated cloud providers
func (sm *SyncManager) GetProviders() map[string]CloudProvider {
	sm.mu.Lock()
	defer sm.mu.Unlock()

	// Return a copy of the map to prevent concurrent map writes/reads
	res := make(map[string]CloudProvider)
	for k, v := range sm.providers {
		res[k] = v
	}
	return res
}

func (sm *SyncManager) initProviders() {
	sm.providers = make(map[string]CloudProvider)
	for name, settings := range sm.config.MultiSync {
		var p CloudProvider
		switch name {
		case "webdav":
			p = &ProviderWebDAV{}
		}

		if p != nil {
			err := p.Authorize(settings)
			if err == nil {
				sm.providers[name] = p
			}
		}
	}
}

func (sm *SyncManager) UpdateConfig(provider string, settings map[string]string) error {
	sm.mu.Lock()
	defer sm.mu.Unlock()

	if sm.config.MultiSync == nil {
		sm.config.MultiSync = make(map[string]map[string]string)
	}

	if len(settings) == 0 {
		delete(sm.config.MultiSync, provider)
	} else {
		sm.config.MultiSync[provider] = settings
	}

	err := SaveConfig(sm.configPath, sm.config)
	if err != nil {
		return err
	}

	// re-init only this provider
	// for simplicity, just re-init all
	sm.initProviders()
	return nil
}

func (sm *SyncManager) UpdateVaultPath(newPath string) {
	sm.mu.Lock()
	defer sm.mu.Unlock()
	sm.vaultPath = newPath
}
