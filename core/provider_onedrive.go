package core

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"time"
)

type ProviderOneDrive struct {
	accessToken  string
	refreshToken string
	clientID     string
	clientSecret string
	client       *http.Client
}

func (p *ProviderOneDrive) Authorize(syncConfig map[string]string) error {
	p.refreshToken = syncConfig["refreshToken"]
	p.clientID = syncConfig["clientId"]
	p.refreshToken = syncConfig["refreshToken"]
	
	if p.clientID == "" {
		p.clientID = "b15665d9-eda6-4092-8539-0eec376afd59"
		p.clientSecret = "qtyfaBBYA403=unZUP40~_#"
	}

	p.client = &http.Client{Timeout: 30 * time.Second}

	// If we have a refresh token, try to get a new access token
	if p.refreshToken != "" {
		return p.refreshAccessToken()
	}

	return fmt.Errorf("OAuth requires a valid Refresh Token. Please complete the authorization flow.")
}

func (p *ProviderOneDrive) refreshAccessToken() error {
	// MS Graph Token Endpoint
	tokenURL := "https://login.microsoftonline.com/common/oauth2/v2.0/token"
	
	data := "client_id=" + p.clientID +
		"&client_secret=" + url.QueryEscape(p.clientSecret) +
		"&grant_type=refresh_token" +
		"&refresh_token=" + p.refreshToken

	if p.clientSecret != "" {
		data += "&client_secret=" + p.clientSecret
	}

	req, _ := http.NewRequest("POST", tokenURL, bytes.NewBufferString(data))
	req.Header.Add("Content-Type", "application/x-www-form-urlencoded")

	resp, err := p.client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()

	if resp.StatusCode != 200 {
		return fmt.Errorf("failed to refresh token, status %d", resp.StatusCode)
	}

	var res map[string]interface{}
	json.NewDecoder(resp.Body).Decode(&res)
	
	if token, ok := res["access_token"].(string); ok {
		p.accessToken = token
		// if a new refresh token is returned, we should theoretically save it back to config
		return nil
	}
	
	return fmt.Errorf("invalid token response")
}

func (p *ProviderOneDrive) UploadVault(vaultData []byte) error {
	if p.accessToken == "" {
		return fmt.Errorf("not authorized")
	}

	url := "https://graph.microsoft.com/v1.0/me/drive/root:/LocalPass/data.vault:/content"
	req, err := http.NewRequest(http.MethodPut, url, bytes.NewReader(vaultData))
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+p.accessToken)
	req.Header.Set("Content-Type", "application/octet-stream")

	resp, err := p.client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return fmt.Errorf("upload failed with status %d", resp.StatusCode)
	}

	return nil
}

func (p *ProviderOneDrive) DownloadVault() ([]byte, error) {
	if p.accessToken == "" {
		return nil, fmt.Errorf("not authorized")
	}

	url := "https://graph.microsoft.com/v1.0/me/drive/root:/LocalPass/data.vault:/content"
	req, err := http.NewRequest(http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+p.accessToken)

	resp, err := p.client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()

	if resp.StatusCode == 404 {
		return nil, fmt.Errorf("file not found")
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, fmt.Errorf("download failed with status %d", resp.StatusCode)
	}

	return io.ReadAll(resp.Body)
}

func (p *ProviderOneDrive) GetLastModified() (time.Time, error) {
	if p.accessToken == "" {
		return time.Time{}, fmt.Errorf("not authorized")
	}

	url := "https://graph.microsoft.com/v1.0/me/drive/root:/LocalPass/data.vault"
	req, err := http.NewRequest(http.MethodGet, url, nil)
	if err != nil {
		return time.Time{}, err
	}
	req.Header.Set("Authorization", "Bearer "+p.accessToken)

	resp, err := p.client.Do(req)
	if err != nil {
		return time.Time{}, err
	}
	defer resp.Body.Close()

	if resp.StatusCode == 404 {
		return time.Time{}, fmt.Errorf("file not found")
	}
	if resp.StatusCode != 200 {
		return time.Time{}, fmt.Errorf("failed to get metadata, status %d", resp.StatusCode)
	}

	var res struct {
		LastModifiedDateTime string `json:"lastModifiedDateTime"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&res); err != nil {
		return time.Time{}, err
	}
	
	return time.Parse(time.RFC3339, res.LastModifiedDateTime)
}

func (p *ProviderOneDrive) GetFileInfo() (*RemoteFileInfo, error) {
	if p.accessToken == "" {
		return nil, fmt.Errorf("not authorized")
	}

	url := "https://graph.microsoft.com/v1.0/me/drive/root:/LocalPass/data.vault"
	req, err := http.NewRequest(http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+p.accessToken)

	resp, err := p.client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()

	if resp.StatusCode == 404 {
		return nil, fmt.Errorf("file not found")
	}
	if resp.StatusCode != 200 {
		return nil, fmt.Errorf("failed to get metadata, status %d", resp.StatusCode)
	}

	var res struct {
		Size                 int64  `json:"size"`
		LastModifiedDateTime string `json:"lastModifiedDateTime"`
		WebURL               string `json:"webUrl"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&res); err != nil {
		return nil, err
	}

	return &RemoteFileInfo{
		Size:         res.Size,
		LastModified: res.LastModifiedDateTime,
		WebURL:       res.WebURL,
	}, nil
}

func (p *ProviderOneDrive) GetUserInfo() (string, error) {
	if p.accessToken == "" {
		return "", fmt.Errorf("not authorized")
	}

	url := "https://graph.microsoft.com/v1.0/me"
	req, err := http.NewRequest(http.MethodGet, url, nil)
	if err != nil {
		return "", err
	}
	req.Header.Set("Authorization", "Bearer "+p.accessToken)

	resp, err := p.client.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()

	if resp.StatusCode != 200 {
		return "", fmt.Errorf("failed to get user info, status %d", resp.StatusCode)
	}

	var res struct {
		UserPrincipalName string `json:"userPrincipalName"`
		DisplayName       string `json:"displayName"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&res); err != nil {
		return "", err
	}

	if res.DisplayName != "" && res.UserPrincipalName != "" {
		return fmt.Sprintf("%s (%s)", res.DisplayName, res.UserPrincipalName), nil
	}
	if res.UserPrincipalName != "" {
		return res.UserPrincipalName, nil
	}
	return "OneDrive User", nil
}
