package core

import (
	"encoding/json"
	"os"
)

// Config represents unencrypted application preferences
type Config struct {
	AutoLockMinutes  int               `json:"autoLockMinutes"`
	EnableBiometrics bool              `json:"enableBiometrics"`
	EnableAuditLog   bool              `json:"enableAuditLog"`
	SyncProvider     string            `json:"syncProvider"` // e.g. "onedrive", "oss", "webdav", ""
	SyncSettings     map[string]string `json:"syncSettings"`
}

// LoadConfig reads the configuration file from disk, returning defaults if not found
func LoadConfig(path string) (*Config, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			// default 5 minutes lock, biometrics off
			return &Config{
				AutoLockMinutes:  5,
				EnableBiometrics: false,
				SyncProvider:     "",
				SyncSettings:     make(map[string]string),
			}, nil
		}
		return nil, err
	}
	
	var config Config
	if err := json.Unmarshal(data, &config); err != nil {
		return nil, err
	}
	
	return &config, nil
}

// SaveConfig writes the configuration to disk
func SaveConfig(path string, config *Config) error {
	data, err := json.MarshalIndent(config, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(path, data, 0644)
}
