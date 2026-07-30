package core

import (
	"encoding/json"
	"os"
)

type Vault struct {
	Items      []PasswordItem `json:"items"`
	DeletedIDs []string       `json:"deletedIds,omitempty"`
}

type PasswordHistory struct {
	Password  string `json:"password"`
	Timestamp int64  `json:"timestamp"`
}

type PasskeyData struct {
	CredentialID string `json:"credentialId"`
	PrivateKey   string `json:"privateKey"`
	RPID         string `json:"rpId"`
	UserHandle   string `json:"userHandle,omitempty"`
	UserName     string `json:"userName,omitempty"`
}

type PasswordItem struct {
	ID         string            `json:"id"`
	Type       string            `json:"type,omitempty"` // "password", "secure_note", "credit_card"
	Title      string            `json:"title"`
	Username   string            `json:"username"`
	Password   string            `json:"password"`
	URL        string            `json:"url,omitempty"`
	Notes      string            `json:"notes,omitempty"`
	IsFavorite bool              `json:"isFavorite"`
	TOTPSecret string            `json:"totpSecret,omitempty"`
	Tags       []string          `json:"tags,omitempty"`
	History    []PasswordHistory `json:"history,omitempty"`
	UpdatedAt  int64             `json:"updatedAt,omitempty"`
	Passkey    *PasskeyData      `json:"passkey,omitempty"`
}

// SaveVault encrypts and saves the vault to the given path.
func SaveVault(path string, key []byte, vault *Vault) error {
	data, err := json.Marshal(vault)
	if err != nil {
		return err
	}

	encryptedData, err := Encrypt(key, data)
	if err != nil {
		return err
	}

	return os.WriteFile(path, encryptedData, 0600)
}

// LoadVault loads and decrypts the vault from the given path.
func LoadVault(path string, key []byte) (*Vault, error) {
	encryptedData, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			// Return empty vault if file doesn't exist
			return &Vault{Items: []PasswordItem{}}, nil
		}
		return nil, err
	}

	data, err := Decrypt(key, encryptedData)
	if err != nil {
		return nil, err
	}

	var vault Vault
	if err := json.Unmarshal(data, &vault); err != nil {
		return nil, err
	}

	// Migrate old passkeys
	for i := range vault.Items {
		if vault.Items[i].Passkey != nil && vault.Items[i].Type != "passkey" {
			vault.Items[i].Type = "passkey"
		}
	}

	return &vault, nil
}

// LoadVaultFromData decrypts the vault from a byte slice.
func LoadVaultFromData(encryptedData []byte, key []byte) (*Vault, error) {
	data, err := Decrypt(key, encryptedData)
	if err != nil {
		return nil, err
	}

	var vault Vault
	if err := json.Unmarshal(data, &vault); err != nil {
		return nil, err
	}

	// Migrate old passkeys
	for i := range vault.Items {
		if vault.Items[i].Passkey != nil && vault.Items[i].Type != "passkey" {
			vault.Items[i].Type = "passkey"
		}
	}

	return &vault, nil
}
