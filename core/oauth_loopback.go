package core

import (
	"context"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/pkg/browser"
)

// LoopbackAuth starts a local HTTP server, opens the browser to the auth URL,
// and waits for the authorization code.
func LoopbackAuth(authURLTemplate string, tokenEndpoint string, clientID string, clientSecret string, scopes string) (string, error) {
	// 1. Start a local listener
	listener, err := net.Listen("tcp", "127.0.0.1:0") // Random port
	if err != nil {
		return "", fmt.Errorf("failed to start local listener: %w", err)
	}
	defer listener.Close()

	port := listener.Addr().(*net.TCPAddr).Port
	redirectURI := fmt.Sprintf("http://127.0.0.1:%d/", port)

	// 2. Format the Authorization URL
	authURL := strings.ReplaceAll(authURLTemplate, "{CLIENT_ID}", url.QueryEscape(clientID))
	authURL = strings.ReplaceAll(authURL, "{REDIRECT_URI}", url.QueryEscape(redirectURI))
	authURL = strings.ReplaceAll(authURL, "{SCOPES}", url.QueryEscape(scopes))

	// Channel to receive the auth code or error
	codeChan := make(chan string)
	errChan := make(chan error)

	// 3. Start HTTP server to receive the callback
	srv := &http.Server{
		Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			code := r.URL.Query().Get("code")
			if code == "" {
				w.Write([]byte("Authorization failed. No code returned. You can close this window."))
				errChan <- fmt.Errorf("no code returned in callback")
				return
			}
			w.Write([]byte("Authorization successful! You can close this window and return to LocalPass."))
			codeChan <- code
		}),
	}

	go func() {
		if err := srv.Serve(listener); err != nil && err != http.ErrServerClosed {
			errChan <- err
		}
	}()

	// 4. Open the browser
	if err := browser.OpenURL(authURL); err != nil {
		// Fallback to letting the user know they need to open it manually (handled by caller if we return err, but let's try our best)
		// We'll ignore the error, maybe Wails handles it better?
	}

	// 5. Wait for the code
	var code string
	select {
	case code = <-codeChan:
	case err := <-errChan:
		return "", err
	case <-time.After(5 * time.Minute):
		return "", fmt.Errorf("authorization timed out")
	}

	// Shutdown the server
	srv.Shutdown(context.Background())

	// 6. Exchange code for token
	data := url.Values{}
	data.Set("client_id", clientID)
	data.Set("redirect_uri", redirectURI)
	data.Set("code", code)
	data.Set("grant_type", "authorization_code")
	if clientSecret != "" {
		data.Set("client_secret", clientSecret)
	}

	req, _ := http.NewRequest("POST", tokenEndpoint, strings.NewReader(data.Encode()))
	req.Header.Add("Content-Type", "application/x-www-form-urlencoded")

	client := &http.Client{Timeout: 10 * time.Second}
	resp, err := client.Do(req)
	if err != nil {
		return "", fmt.Errorf("failed to exchange token: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != 200 {
		return "", fmt.Errorf("token exchange failed with status: %d", resp.StatusCode)
	}

	var res map[string]interface{}
	if err := json.NewDecoder(resp.Body).Decode(&res); err != nil {
		return "", fmt.Errorf("failed to decode token response: %w", err)
	}

	if refreshToken, ok := res["refresh_token"].(string); ok {
		return refreshToken, nil
	}

	return "", fmt.Errorf("no refresh_token in response")
}

func PerformOneDriveLoopbackAuth() (string, error) {
	clientID := "b15665d9-eda6-4092-8539-0eec376afd59" // Rclone's Client ID for OneDrive
	clientSecret := "qtyfaBBYA403=unZUP40~_#"
	authURL := "https://login.microsoftonline.com/common/oauth2/v2.0/authorize?client_id={CLIENT_ID}&response_type=code&redirect_uri={REDIRECT_URI}&scope={SCOPES}"
	tokenEndpoint := "https://login.microsoftonline.com/common/oauth2/v2.0/token"
	scopes := "offline_access Files.ReadWrite"

	return LoopbackAuth(authURL, tokenEndpoint, clientID, clientSecret, scopes)
}

func PerformGDriveLoopbackAuth() (string, error) {
	clientID := "202264815644.apps.googleusercontent.com" // Rclone's Client ID for GDrive
	clientSecret := "X4Z3ca8xfWDb1Voo-F9a7ZxJ" // Public Rclone Secret
	authURL := "https://accounts.google.com/o/oauth2/auth?client_id={CLIENT_ID}&response_type=code&redirect_uri={REDIRECT_URI}&scope={SCOPES}&access_type=offline&prompt=consent"
	tokenEndpoint := "https://oauth2.googleapis.com/token"
	scopes := "https://www.googleapis.com/auth/drive.appdata"

	return LoopbackAuth(authURL, tokenEndpoint, clientID, clientSecret, scopes)
}
