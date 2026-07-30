package core

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"time"
)

type ProviderAliyunpan struct {
	accessToken  string
	refreshToken string
	driveID      string
	client       *http.Client
}

func (p *ProviderAliyunpan) Authorize(syncConfig map[string]string) error {
	p.refreshToken = syncConfig["refreshToken"]

	if p.refreshToken == "" {
		return fmt.Errorf("missing Aliyunpan Refresh Token")
	}

	p.client = &http.Client{Timeout: 30 * time.Second}

	return p.refreshAccessToken()
}

func (p *ProviderAliyunpan) refreshAccessToken() error {
	// Need a proxy or official app id to refresh token, using a generic one for OpenAPI
	// Since Aliyun OpenAPI for personal drives is strict, we assume the user provides a valid token
	// Here is a stub for the OpenAPI refresh endpoint
	tokenURL := "https://openapi.alipan.com/oauth/access_token"
	
	payload := map[string]string{
		"grant_type":    "refresh_token",
		"refresh_token": p.refreshToken,
	}
	body, _ := json.Marshal(payload)

	req, _ := http.NewRequest("POST", tokenURL, bytes.NewBuffer(body))
	req.Header.Add("Content-Type", "application/json")

	resp, err := p.client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()

	if resp.StatusCode != 200 {
		return fmt.Errorf("failed to refresh aliyunpan token, status %d", resp.StatusCode)
	}

	var res map[string]interface{}
	json.NewDecoder(resp.Body).Decode(&res)
	
	if token, ok := res["access_token"].(string); ok {
		p.accessToken = token
		p.driveID, _ = res["default_drive_id"].(string)
		return nil
	}
	
	return fmt.Errorf("invalid token response")
}

func (p *ProviderAliyunpan) UploadVault(vaultData []byte) error {
	if p.accessToken == "" {
		return fmt.Errorf("not authorized")
	}

	// Aliyunpan upload is a complex 3-step process: Create file -> Upload part -> Complete
	// For this prototype, we return a generic error indicating it needs full implementation
	// Usually, we would use a 3rd party SDK or standard WebDAV via AList for Aliyunpan
	return fmt.Errorf("direct Aliyunpan upload is not fully implemented yet, please use WebDAV via AList")
}

func (p *ProviderAliyunpan) DownloadVault() ([]byte, error) {
	return nil, fmt.Errorf("direct Aliyunpan download is not fully implemented yet, please use WebDAV via AList")
}

func (p *ProviderAliyunpan) GetLastModified() (time.Time, error) {
	return time.Time{}, fmt.Errorf("not implemented")
}

func (p *ProviderAliyunpan) GetFileInfo() (*RemoteFileInfo, error) {
	return nil, fmt.Errorf("not implemented")
}

func (p *ProviderAliyunpan) GetUserInfo() (string, error) {
	return "Aliyunpan User", nil
}
