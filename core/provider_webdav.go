package core

import (
	"bytes"
	"fmt"
	"io"
	"net/http"
	"time"
)

type ProviderWebDAV struct {
	endpoint string
	username string
	password string
	client   *http.Client
}

func (p *ProviderWebDAV) Authorize(syncConfig map[string]string) error {
	p.endpoint = syncConfig["endpoint"]
	p.username = syncConfig["username"]
	p.password = syncConfig["password"]

	if p.endpoint == "" || p.username == "" || p.password == "" {
		return fmt.Errorf("missing WebDAV configuration")
	}

	p.client = &http.Client{Timeout: 30 * time.Second}
	
	// Ensure endpoint ends with /
	if p.endpoint[len(p.endpoint)-1] != '/' {
		p.endpoint += "/"
	}
	
	return nil
}

func (p *ProviderWebDAV) UploadVault(vaultData []byte) error {
	url := p.endpoint + "data.vault"
	req, err := http.NewRequest(http.MethodPut, url, bytes.NewReader(vaultData))
	if err != nil {
		return err
	}
	req.SetBasicAuth(p.username, p.password)
	req.Header.Set("Content-Type", "application/octet-stream")

	resp, err := p.client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return fmt.Errorf("WebDAV upload failed with status %d", resp.StatusCode)
	}

	return nil
}

func (p *ProviderWebDAV) DownloadVault() ([]byte, error) {
	url := p.endpoint + "data.vault"
	req, err := http.NewRequest(http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	req.SetBasicAuth(p.username, p.password)

	resp, err := p.client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()

	if resp.StatusCode == http.StatusNotFound {
		return nil, fmt.Errorf("file not found")
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, fmt.Errorf("WebDAV download failed with status %d", resp.StatusCode)
	}

	return io.ReadAll(resp.Body)
}

func (p *ProviderWebDAV) GetLastModified() (time.Time, error) {
	url := p.endpoint + "data.vault"
	req, err := http.NewRequest("PROPFIND", url, nil)
	if err != nil {
		return time.Time{}, err
	}
	req.SetBasicAuth(p.username, p.password)
	req.Header.Set("Depth", "0")

	resp, err := p.client.Do(req)
	if err != nil {
		return time.Time{}, err
	}
	defer resp.Body.Close()

	if resp.StatusCode == http.StatusNotFound {
		return time.Time{}, fmt.Errorf("file not found")
	}

	// For simplicity, we just parse the Last-Modified header if the server returns it, 
	// otherwise we'd need to parse the XML response from PROPFIND.
	lm := resp.Header.Get("Last-Modified")
	if lm != "" {
		if t, err := time.Parse(http.TimeFormat, lm); err == nil {
			return t, nil
		}
	}
	
	return time.Time{}, fmt.Errorf("LastModified not found")
}

func (p *ProviderWebDAV) GetFileInfo() (*RemoteFileInfo, error) {
	url := p.endpoint + "data.vault"
	req, err := http.NewRequest("HEAD", url, nil)
	if err != nil {
		return nil, err
	}
	req.SetBasicAuth(p.username, p.password)

	resp, err := p.client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()

	if resp.StatusCode == http.StatusNotFound {
		return nil, fmt.Errorf("file not found")
	}

	lm := resp.Header.Get("Last-Modified")
	lastModified := ""
	if t, err := time.Parse(http.TimeFormat, lm); err == nil {
		lastModified = t.Format(time.RFC3339)
	}

	size := int64(0)
	if resp.ContentLength > 0 {
		size = resp.ContentLength
	}

	return &RemoteFileInfo{
		Size:         size,
		LastModified: lastModified,
		WebURL:       url, // The direct file URL
	}, nil
}

func (p *ProviderWebDAV) GetUserInfo() (string, error) {
	if p.username != "" {
		return p.username, nil
	}
	return "WebDAV User", nil
}
