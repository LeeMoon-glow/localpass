package core

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"time"
)

type LocalServer struct {
	server *http.Server
	
	// Callbacks to interact with the main app state
	GetPasswordsFunc func() ([]PasswordItem, error)
	AddPasswordFunc  func(item PasswordItem) error
	
	AuditManager *AuditManager
}

func NewLocalServer(getPasswords func() ([]PasswordItem, error), addPassword func(item PasswordItem) error, auditMgr *AuditManager) *LocalServer {
	return &LocalServer{
		GetPasswordsFunc: getPasswords,
		AddPasswordFunc:  addPassword,
		AuditManager:     auditMgr,
	}
}

func (s *LocalServer) Start() {
	mux := http.NewServeMux()
	mux.HandleFunc("/api/passwords", s.handleGetPasswords)
	mux.HandleFunc("/api/save", s.handleSavePassword)
	mux.HandleFunc("/api/webauthn/create", s.handleWebAuthnCreate)
	mux.HandleFunc("/api/webauthn/get", s.handleWebAuthnGet)
	mux.HandleFunc("/api/verify", s.handleVerify)

	s.server = &http.Server{
		Addr:    "127.0.0.1:4848",
		Handler: corsMiddleware(mux),
	}

	go func() {
		// Suppress error when server is intentionally closed
		if err := s.server.ListenAndServe(); err != nil && err != http.ErrServerClosed {
			panic(err)
		}
	}()
}

func (s *LocalServer) Stop() {
	if s.server != nil {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		s.server.Shutdown(ctx)
	}
}

func corsMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// In production, restrict this to specific extension IDs for security
		w.Header().Set("Access-Control-Allow-Origin", "*")
		w.Header().Set("Access-Control-Allow-Methods", "GET, POST, OPTIONS")
		w.Header().Set("Access-Control-Allow-Headers", "Content-Type, Authorization")
		
		if r.Method == "OPTIONS" {
			w.WriteHeader(http.StatusOK)
			return
		}
		next.ServeHTTP(w, r)
	})
}

func (s *LocalServer) handleGetPasswords(w http.ResponseWriter, r *http.Request) {
	if r.Method != "GET" {
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}

	domain := r.URL.Query().Get("domain")
	
	passwords, err := s.GetPasswordsFunc()
	if err != nil {
		http.Error(w, err.Error(), http.StatusUnauthorized)
		return
	}

	var matched []PasswordItem
	for _, p := range passwords {
		// Simple domain matching logic
		if domain != "" && p.URL != "" && strings.Contains(strings.ToLower(p.URL), strings.ToLower(domain)) {
			matched = append(matched, p)
		} else if domain == "" {
			matched = append(matched, p) // return all if no domain specified
		}
	}

	// Always return an array
	if matched == nil {
		matched = []PasswordItem{}
	}

	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(matched)

	if s.AuditManager != nil && domain != "" {
		s.AuditManager.LogEvent("EXTENSION", "Fetch Passwords", domain, "SUCCESS", "")
	}
}

func (s *LocalServer) handleSavePassword(w http.ResponseWriter, r *http.Request) {
	if r.Method != "POST" {
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}

	var req PasswordItem
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, "Invalid body", http.StatusBadRequest)
		return
	}

	if err := s.AddPasswordFunc(req); err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}

	w.WriteHeader(http.StatusOK)
	json.NewEncoder(w).Encode(map[string]interface{}{"success": true})

	if s.AuditManager != nil {
		target := req.Username + "@" + req.URL
		s.AuditManager.LogEvent("VAULT", "Save Password", target, "SUCCESS", "")
	}
}

func (s *LocalServer) handleWebAuthnCreate(w http.ResponseWriter, r *http.Request) {
	if r.Method != "POST" {
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}
	
	var req WebAuthnCreateRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	
	resp, err := GenerateWebAuthnCreateResponse(req)
	if err != nil {
		if s.AuditManager != nil {
			s.AuditManager.LogEvent("AUTH", "Passkey Create", req.RPID, "FAILED", err.Error())
		}
		json.NewEncoder(w).Encode(map[string]string{"error": err.Error()})
		return
	}
	
	// Create a new password item to hold the passkey
	item := PasswordItem{
		ID:       resp.ID, // Use credential ID as item ID for easy lookup
		Type:     "passkey",
		Title:    req.RPName + " (Passkey)",
		Username: req.UserName,
		URL:      "https://" + req.RPID,
		Passkey:  &resp.Passkey,
	}
	
	err = s.AddPasswordFunc(item)
	if err != nil {
		json.NewEncoder(w).Encode(map[string]string{"error": err.Error()})
		return
	}
	
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(resp)

	if s.AuditManager != nil {
		s.AuditManager.LogEvent("AUTH", "Passkey Create", req.RPID, "SUCCESS", "")
	}
}

func (s *LocalServer) handleWebAuthnGet(w http.ResponseWriter, r *http.Request) {
	if r.Method != "POST" {
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}
	
	var req WebAuthnGetRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	
	passwords, err := s.GetPasswordsFunc()
	if err != nil {
		json.NewEncoder(w).Encode(map[string]string{"error": "Failed to get passwords"})
		return
	}
	
	// Find a passkey for this RP
	var targetPasskey *PasskeyData
	for _, p := range passwords {
		if p.Passkey != nil && p.Passkey.RPID == req.RPID {
			// If CredentialID is provided, match exactly
			if req.CredentialID != "" {
				if p.Passkey.CredentialID == req.CredentialID {
					targetPasskey = p.Passkey
					break
				}
			} else {
				// Fallback to first one if no CredentialID provided
				targetPasskey = p.Passkey
				break
			}
		}
	}
	
	if targetPasskey == nil {
		json.NewEncoder(w).Encode(map[string]string{"error": "No passkey found for this website"})
		return
	}
	
	resp, err := GenerateWebAuthnGetResponse(req, targetPasskey)
	if err != nil {
		if s.AuditManager != nil {
			s.AuditManager.LogEvent("AUTH", "Passkey Sign-in", req.RPID, "FAILED", err.Error())
		}
		json.NewEncoder(w).Encode(map[string]string{"error": err.Error()})
		return
	}
	
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(resp)

	if s.AuditManager != nil {
		s.AuditManager.LogEvent("AUTH", "Passkey Sign-in", req.RPID, "SUCCESS", "")
	}
}

func (s *LocalServer) handleVerify(w http.ResponseWriter, r *http.Request) {
	if r.Method != "POST" {
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}

	err := AuthenticateBiometric("验证以在网页中填充密码")
	if err != nil {
		if s.AuditManager != nil {
			s.AuditManager.LogEvent("AUTH", "Biometric Verify", "Autofill", "FAILED", err.Error())
		}
		http.Error(w, "Verification failed", http.StatusUnauthorized)
		return
	}

	w.WriteHeader(http.StatusOK)
	json.NewEncoder(w).Encode(map[string]bool{"success": true})

	if s.AuditManager != nil {
		s.AuditManager.LogEvent("AUTH", "Biometric Verify", "Autofill", "SUCCESS", "")
	}
}
