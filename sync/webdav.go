package sync

import (
	"bytes"
	"io"
	"time"

	"github.com/studio-b12/gowebdav"
)

type WebDAVProvider struct {
	client *gowebdav.Client
}

// NewWebDAVProvider creates a new WebDAV provider instance
func NewWebDAVProvider(url, username, password string) *WebDAVProvider {
	client := gowebdav.NewClient(url, username, password)
	return &WebDAVProvider{client: client}
}

// Init tests the connection
func (w *WebDAVProvider) Init() error {
	return w.client.Connect()
}

// Push uploads the encrypted vault blob to the WebDAV server
func (w *WebDAVProvider) Push(encryptedData []byte) error {
	// We save it to the root of the WebDAV share as localpass_vault.dat
	return w.client.WriteStream("/localpass_vault.dat", bytes.NewReader(encryptedData), 0644)
}

// Pull downloads the encrypted vault blob from the WebDAV server
func (w *WebDAVProvider) Pull() ([]byte, error) {
	reader, err := w.client.ReadStream("/localpass_vault.dat")
	if err != nil {
		return nil, err
	}
	defer reader.Close()
	return io.ReadAll(reader)
}

// GetRevision returns the last modified time as a revision string
func (w *WebDAVProvider) GetRevision() (string, error) {
	info, err := w.client.Stat("/localpass_vault.dat")
	if err != nil {
		return "", err
	}
	return info.ModTime().Format(time.RFC3339), nil
}
