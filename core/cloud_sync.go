package core

import (
	"errors"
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
	mu           sync.Mutex
	provider     CloudProvider
	config       *Config
	configPath   string
	vaultPath    string
}

func NewSyncManager(config *Config, configPath string, vaultPath string) *SyncManager {
	sm := &SyncManager{
		config:     config,
		configPath: configPath,
		vaultPath:  vaultPath,
	}
	sm.initProvider()
	return sm
}

// Provider returns the underlying configured cloud provider
func (sm *SyncManager) Provider() CloudProvider {
	return sm.provider
}

func (sm *SyncManager) initProvider() error {
	if sm.config.SyncProvider == "" {
		sm.provider = nil
		return nil
	}
	
	var p CloudProvider
	switch sm.config.SyncProvider {
	case "oss":
		p = &ProviderOSS{}
	case "webdav":
		p = &ProviderWebDAV{}
	case "onedrive":
		p = &ProviderOneDrive{}
	case "gdrive":
		p = &ProviderGDrive{}
	case "aliyunpan":
		p = &ProviderAliyunpan{}
	default:
		sm.provider = nil
		return nil
	}
	
	err := p.Authorize(sm.config.SyncSettings)
	if err != nil {
		sm.provider = nil
		return err
	}
	
	sm.provider = p
	return nil
}

func (sm *SyncManager) UpdateConfig(provider string, settings map[string]string) error {
	sm.mu.Lock()
	defer sm.mu.Unlock()
	
	sm.config.SyncProvider = provider
	if sm.config.SyncSettings == nil {
		sm.config.SyncSettings = make(map[string]string)
	}
	for k, v := range settings {
		sm.config.SyncSettings[k] = v
	}
	
	err := SaveConfig(sm.configPath, sm.config)
	if err != nil {
		return err
	}
	
	return sm.initProvider()
}

// SyncUp uploads the current vault if a provider is configured
func (sm *SyncManager) SyncUp(vaultData []byte) error {
	sm.mu.Lock()
	p := sm.provider
	sm.mu.Unlock()
	
	if p == nil {
		return nil // Sync not enabled
	}
	
	return p.UploadVault(vaultData)
}

// SyncDown fetches the remote vault if a provider is configured
func (sm *SyncManager) SyncDown() ([]byte, error) {
	sm.mu.Lock()
	p := sm.provider
	sm.mu.Unlock()
	
	if p == nil {
		return nil, errors.New("sync not enabled")
	}
	
	return p.DownloadVault()
}
