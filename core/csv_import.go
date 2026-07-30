package core

import (
	"crypto/rand"
	"encoding/csv"
	"fmt"
	"strings"
)

// CSVImportResult holds statistics and any errors from the import process.
type CSVImportResult struct {
	Total    int      `json:"total"`
	Imported int      `json:"imported"`
	Skipped  int      `json:"skipped"`
	Errors   []string `json:"errors"`
}

// ParseCSVPasswords detects the CSV format and maps it to a PasswordItem slice.
//
// Supported export formats:
//   - Google Chrome / Edge: name, url, username, password
//   - Mozilla Firefox:      url, username, password, httpRealm, ...
//   - Bitwarden:            type, name, notes, login_uri, login_username, login_password
//   - 1Password (generic):  title, website, username, password, notes
func ParseCSVPasswords(csvContent string) ([]PasswordItem, *CSVImportResult, error) {
	reader := csv.NewReader(strings.NewReader(strings.TrimSpace(csvContent)))
	reader.LazyQuotes = true
	reader.TrimLeadingSpace = true

	records, err := reader.ReadAll()
	if err != nil {
		return nil, nil, fmt.Errorf("CSV 解析失败: %w", err)
	}

	if len(records) < 2 {
		return []PasswordItem{}, &CSVImportResult{Total: 0}, nil
	}

	header := normalizeHeader(records[0])
	result := &CSVImportResult{}
	var items []PasswordItem

	for i, row := range records[1:] {
		if len(row) == 0 {
			continue
		}
		result.Total++

		item, skip, msg := mapRowToItem(header, row)
		if skip {
			result.Skipped++
			if msg != "" {
				result.Errors = append(result.Errors, fmt.Sprintf("行 %d: %s", i+2, msg))
			}
			continue
		}

		items = append(items, *item)
		result.Imported++
	}

	return items, result, nil
}

// ─── helpers ────────────────────────────────────────────────────────────────

func normalizeHeader(row []string) []string {
	h := make([]string, len(row))
	for i, v := range row {
		h[i] = strings.ToLower(strings.TrimSpace(v))
	}
	return h
}

// findCol returns the first matching column index, or -1.
func findCol(header []string, candidates ...string) int {
	for _, c := range candidates {
		for i, h := range header {
			if h == c {
				return i
			}
		}
	}
	return -1
}

func safeGet(row []string, idx int) string {
	if idx < 0 || idx >= len(row) {
		return ""
	}
	return strings.TrimSpace(row[idx])
}

// mapRowToItem converts a CSV row to a PasswordItem.
// Returns (item, shouldSkip, skipReason).
func mapRowToItem(header, row []string) (*PasswordItem, bool, string) {
	titleIdx    := findCol(header, "name", "title", "login_name")
	urlIdx      := findCol(header, "url", "login_uri", "website", "formactionorigin")
	usernameIdx := findCol(header, "username", "login_username", "user name")
	passwordIdx := findCol(header, "password", "login_password")
	notesIdx    := findCol(header, "notes", "comment", "note")

	pass := safeGet(row, passwordIdx)
	if pass == "" {
		return nil, true, "密码为空，已跳过"
	}

	title := safeGet(row, titleIdx)
	if title == "" {
		// Derive a title from the URL when the format has no "name" column (e.g. Firefox)
		rawURL := safeGet(row, urlIdx)
		clean := strings.TrimPrefix(strings.TrimPrefix(rawURL, "https://"), "http://")
		if host := strings.SplitN(clean, "/", 2)[0]; host != "" {
			title = host
		} else {
			title = "导入条目"
		}
	}

	return &PasswordItem{
		ID:       generateID(),
		Title:    title,
		URL:      safeGet(row, urlIdx),
		Username: safeGet(row, usernameIdx),
		Password: pass,
		Notes:    safeGet(row, notesIdx),
	}, false, ""
}

// generateID creates a crypto-random UUID v4.
func generateID() string {
	var b [16]byte
	_, _ = rand.Read(b[:])
	b[6] = (b[6] & 0x0f) | 0x40
	b[8] = (b[8] & 0x3f) | 0x80
	return fmt.Sprintf("%x-%x-%x-%x-%x", b[0:4], b[4:6], b[6:8], b[8:10], b[10:])
}
