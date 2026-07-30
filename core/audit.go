package core

import (
	"encoding/json"
	"fmt"
	"os"
	"sync"
	"time"
)

type AuditLog struct {
	ID        string `json:"id"`
	Timestamp int64  `json:"timestamp"`
	Type      string `json:"type"`   // "EXTENSION", "AUTH", "VAULT"
	Action    string `json:"action"` // "Autofill", "Biometric Verify", "Save Password", "WebAuthn"
	Target    string `json:"target"` // domain or username
	Status    string `json:"status"` // "SUCCESS", "FAILED"
	Reason    string `json:"reason,omitempty"`
}

type AuditManager struct {
	mu         sync.Mutex
	config     *Config
	logFile    string
	logs       []AuditLog
}

func NewAuditManager(config *Config, logFile string) *AuditManager {
	mgr := &AuditManager{
		config:  config,
		logFile: logFile,
		logs:    make([]AuditLog, 0),
	}
	mgr.loadLogs()
	return mgr
}

func (m *AuditManager) loadLogs() {
	data, err := os.ReadFile(m.logFile)
	if err == nil {
		var loaded []AuditLog
		if err := json.Unmarshal(data, &loaded); err == nil {
			m.logs = loaded
		}
	}
}

func (m *AuditManager) saveLogs() error {
	data, err := json.MarshalIndent(m.logs, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(m.logFile, data, 0644)
}

func (m *AuditManager) LogEvent(eventType, action, target, status, reason string) {
	if m.config == nil || !m.config.EnableAuditLog {
		return
	}

	m.mu.Lock()
	defer m.mu.Unlock()

	log := AuditLog{
		ID:        fmt.Sprintf("%d", time.Now().UnixNano()),
		Timestamp: time.Now().UnixMilli(),
		Type:      eventType,
		Action:    action,
		Target:    target,
		Status:    status,
		Reason:    reason,
	}

	// prepend new log
	m.logs = append([]AuditLog{log}, m.logs...)
	
	// Keep last 1000 logs
	if len(m.logs) > 1000 {
		m.logs = m.logs[:1000]
	}

	m.saveLogs()
}

func (m *AuditManager) GetLogs() []AuditLog {
	m.mu.Lock()
	defer m.mu.Unlock()

	// Return a copy
	res := make([]AuditLog, len(m.logs))
	copy(res, m.logs)
	return res
}

func (m *AuditManager) ClearLogs() error {
	m.mu.Lock()
	defer m.mu.Unlock()

	m.logs = make([]AuditLog, 0)
	return m.saveLogs()
}
