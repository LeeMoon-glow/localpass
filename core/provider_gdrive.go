package core

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"time"
)

type ProviderGDrive struct {
	accessToken  string
	refreshToken string
	clientID     string
	clientSecret string
	client       *http.Client
}

func (p *ProviderGDrive) Authorize(syncConfig map[string]string) error {
	p.refreshToken = syncConfig["refreshToken"]
	p.clientID = syncConfig["clientId"]
	p.clientSecret = syncConfig["clientSecret"]

	if p.clientID == "" {
		p.clientID = "202264815644.apps.googleusercontent.com"
		p.clientSecret = "X4Z3ca8xfWDb1Voo-F9a7ZxJ"
	}

	if p.clientSecret == "" {
		return fmt.Errorf("missing Google Drive Client ID or Secret")
	}

	p.client = &http.Client{Timeout: 30 * time.Second}

	if p.refreshToken != "" {
		return p.refreshAccessToken()
	}

	return fmt.Errorf("OAuth requires a valid Refresh Token. Please complete the authorization flow.")
}

func (p *ProviderGDrive) refreshAccessToken() error {
	tokenURL := "https://oauth2.googleapis.com/token"
	data := "client_id=" + p.clientID +
		"&client_secret=" + p.clientSecret +
		"&grant_type=refresh_token" +
		"&refresh_token=" + p.refreshToken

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
		return nil
	}
	
	return fmt.Errorf("invalid token response")
}

func (p *ProviderGDrive) getFileID() (string, error) {
	url := "https://www.googleapis.com/drive/v3/files?spaces=appDataFolder&q=name='data.vault'"
	req, _ := http.NewRequest("GET", url, nil)
	req.Header.Set("Authorization", "Bearer "+p.accessToken)
	
	resp, err := p.client.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	
	if resp.StatusCode != 200 {
		return "", fmt.Errorf("failed to list files, status %d", resp.StatusCode)
	}
	
	var res struct {
		Files []struct {
			Id string `json:"id"`
		} `json:"files"`
	}
	json.NewDecoder(resp.Body).Decode(&res)
	
	if len(res.Files) > 0 {
		return res.Files[0].Id, nil
	}
	return "", nil
}

func (p *ProviderGDrive) UploadVault(vaultData []byte) error {
	if p.accessToken == "" {
		return fmt.Errorf("not authorized")
	}

	fileID, err := p.getFileID()
	if err != nil {
		return err
	}

	var url, method string
	if fileID != "" {
		// Update existing file
		url = "https://www.googleapis.com/upload/drive/v3/files/" + fileID + "?uploadType=media"
		method = "PATCH"
	} else {
		// Create new file
		// Need multipart upload for appDataFolder creation
		url = "https://www.googleapis.com/upload/drive/v3/files?uploadType=multipart"
		method = "POST"
		
		boundary := "foo_bar_baz"
		body := new(bytes.Buffer)
		
		// Metadata part
		body.WriteString("--" + boundary + "\r\n")
		body.WriteString("Content-Type: application/json; charset=UTF-8\r\n\r\n")
		metadata := `{"name": "data.vault", "parents": ["appDataFolder"]}`
		body.WriteString(metadata + "\r\n")
		
		// Media part
		body.WriteString("--" + boundary + "\r\n")
		body.WriteString("Content-Type: application/octet-stream\r\n\r\n")
		body.Write(vaultData)
		body.WriteString("\r\n--" + boundary + "--")
		
		req, _ := http.NewRequest(method, url, body)
		req.Header.Set("Authorization", "Bearer "+p.accessToken)
		req.Header.Set("Content-Type", "multipart/related; boundary="+boundary)
		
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

	// Update logic for existing file
	req, _ := http.NewRequest(method, url, bytes.NewReader(vaultData))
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

func (p *ProviderGDrive) DownloadVault() ([]byte, error) {
	if p.accessToken == "" {
		return nil, fmt.Errorf("not authorized")
	}

	fileID, err := p.getFileID()
	if err != nil {
		return nil, err
	}
	if fileID == "" {
		return nil, fmt.Errorf("file not found")
	}

	url := "https://www.googleapis.com/drive/v3/files/" + fileID + "?alt=media"
	req, _ := http.NewRequest("GET", url, nil)
	req.Header.Set("Authorization", "Bearer "+p.accessToken)

	resp, err := p.client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, fmt.Errorf("download failed with status %d", resp.StatusCode)
	}

	return io.ReadAll(resp.Body)
}

func (p *ProviderGDrive) GetLastModified() (time.Time, error) {
	if p.accessToken == "" {
		return time.Time{}, fmt.Errorf("not authorized")
	}

	fileID, err := p.getFileID()
	if err != nil {
		return time.Time{}, err
	}
	if fileID == "" {
		return time.Time{}, fmt.Errorf("file not found")
	}

	url := "https://www.googleapis.com/drive/v3/files/" + fileID + "?fields=modifiedTime"
	req, _ := http.NewRequest("GET", url, nil)
	req.Header.Set("Authorization", "Bearer "+p.accessToken)

	resp, err := p.client.Do(req)
	if err != nil {
		return time.Time{}, err
	}
	defer resp.Body.Close()

	if resp.StatusCode != 200 {
		return time.Time{}, fmt.Errorf("failed to get metadata, status %d", resp.StatusCode)
	}

	var res struct {
		ModifiedTime string `json:"modifiedTime"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&res); err != nil {
		return time.Time{}, err
	}

	return time.Parse(time.RFC3339, res.ModifiedTime)
}

func (p *ProviderGDrive) GetFileInfo() (*RemoteFileInfo, error) {
	if p.accessToken == "" {
		return nil, fmt.Errorf("not authorized")
	}

	fileID, err := p.getFileID()
	if err != nil {
		return nil, err
	}
	if fileID == "" {
		return nil, fmt.Errorf("file not found")
	}

	url := "https://www.googleapis.com/drive/v3/files/" + fileID + "?fields=modifiedTime,size,webViewLink"
	req, _ := http.NewRequest("GET", url, nil)
	req.Header.Set("Authorization", "Bearer "+p.accessToken)

	resp, err := p.client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()

	if resp.StatusCode != 200 {
		return nil, fmt.Errorf("failed to get metadata, status %d", resp.StatusCode)
	}

	var res struct {
		Size         string `json:"size"`
		ModifiedTime string `json:"modifiedTime"`
		WebViewLink  string `json:"webViewLink"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&res); err != nil {
		return nil, err
	}

	var size int64
	fmt.Sscanf(res.Size, "%d", &size)

	return &RemoteFileInfo{
		Size:         size,
		LastModified: res.ModifiedTime,
		WebURL:       res.WebViewLink,
	}, nil
}

func (p *ProviderGDrive) GetUserInfo() (string, error) {
	if p.accessToken == "" {
		return "", fmt.Errorf("not authorized")
	}

	url := "https://www.googleapis.com/drive/v3/about?fields=user"
	req, _ := http.NewRequest("GET", url, nil)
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
		User struct {
			DisplayName  string `json:"displayName"`
			EmailAddress string `json:"emailAddress"`
		} `json:"user"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&res); err != nil {
		return "", err
	}

	if res.User.DisplayName != "" && res.User.EmailAddress != "" {
		return fmt.Sprintf("%s (%s)", res.User.DisplayName, res.User.EmailAddress), nil
	}
	if res.User.EmailAddress != "" {
		return res.User.EmailAddress, nil
	}
	return "Google Drive User", nil
}
