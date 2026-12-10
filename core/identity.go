package core

import (
	"net/url"
	"strings"
)

// IdentityKey identifies "same platform + same account" for dedup and merge.
//
// Format: "<type>|<normalized host>|<normalized username>".
// - password / passkey types use host+username.
// - secure_note / credit_card (no host/user) fall back to "type|title".
func IdentityKey(itemType, rawURL, username string) string {
	t := strings.ToLower(strings.TrimSpace(itemType))
	if t == "" {
		t = "password"
	}
	switch t {
	case "password", "passkey":
		return t + "|" + NormalizeHost(rawURL) + "|" + NormalizeUser(username)
	default:
		return t + "|" + strings.ToLower(strings.TrimSpace(username)) + "|" + strings.ToLower(strings.TrimSpace(rawURL))
	}
}

// NormalizeHost lowercases and strips scheme / www. / port / path / query.
//
//	"https://WWW.GitHub.com:443/foo?x=1" -> "github.com"
func NormalizeHost(rawURL string) string {
	s := strings.TrimSpace(rawURL)
	if s == "" {
		return ""
	}
	if !strings.Contains(s, "://") {
		s = "https://" + s
	}
	u, err := url.Parse(s)
	if err != nil || u.Host == "" {
		// Fallback: treat raw string as host, strip path manually.
		s = strings.ToLower(s)
		if i := strings.Index(s, "/"); i >= 0 {
			s = s[:i]
		}
		if i := strings.Index(s, "?"); i >= 0 {
			s = s[:i]
		}
		s = strings.TrimPrefix(s, "www.")
		return s
	}
	host := strings.ToLower(u.Hostname())
	host = strings.TrimPrefix(host, "www.")
	return host
}

// NormalizeUser trims and lowercases the account name.
func NormalizeUser(u string) string {
	return strings.ToLower(strings.TrimSpace(u))
}
