package core

import (
	"encoding/json"
	"os"
)

// Config represents unencrypted application preferences
type Config struct {
	AutoLockMinutes  int                          `json:"autoLockMinutes"`
	EnableBiometrics bool                         `json:"enableBiometrics"`
	EnableAuditLog   bool                         `json:"enableAuditLog"`
	VaultPath        string                       `json:"vaultPath,omitempty"` // Custom path for vault.dat
	DeviceID         string                       `json:"deviceId,omitempty"`  // Stable per-device ID for history/merge attribution
	VaultSchema      int                          `json:"vaultSchema,omitempty"`
	MultiSync        map[string]map[string]string `json:"multiSync"` // map[provider] -> settings

	// KeepInBackground 关闭窗口时驻留后台（最小化，本地服务保持可用）。
	// 用指针区分「未设置」与「显式关闭」：未设置时默认开启。
	KeepInBackground *bool `json:"keepInBackground,omitempty"`
	// AutoStart 开机自启（以服务模式静默启动，仅监听本地服务）。
	AutoStart bool `json:"autoStart,omitempty"`
	// ServiceAddr 本地服务监听地址，默认 127.0.0.1:4848（浏览器扩展写死了这个端口）。
	ServiceAddr string `json:"serviceAddr,omitempty"`

	// ExtensionToken 浏览器扩展访问本地服务所需的令牌。
	//
	// 只监听回环不足以防护：网页（Origin: https://…）和本机其它进程都能连 127.0.0.1，
	// 没有令牌的话它们能直接读走凭据。令牌只在「浏览器插件」页面展示给用户，
	// 由用户填入扩展；轮换后旧令牌立即失效。
	ExtensionToken string `json:"extensionToken,omitempty"`
}

// BackgroundResident 是否在关闭窗口后驻留后台。缺省为 true。
func (c *Config) BackgroundResident() bool {
	if c == nil || c.KeepInBackground == nil {
		return true
	}
	return *c.KeepInBackground
}

// SetBackgroundResident 显式设置驻留开关。
func (c *Config) SetBackgroundResident(v bool) {
	if c == nil {
		return
	}
	c.KeepInBackground = &v
}

// ListenAddr 本地服务监听地址，空则回落到默认值。
func (c *Config) ListenAddr() string {
	if c == nil || c.ServiceAddr == "" {
		return DefaultAddr
	}
	return c.ServiceAddr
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
				MultiSync:        make(map[string]map[string]string),
			}, nil
		}
		return nil, err
	}

	var config Config
	if err := json.Unmarshal(data, &config); err != nil {
		return nil, err
	}

	if config.MultiSync == nil {
		config.MultiSync = make(map[string]map[string]string)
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
