package main

import (
	"encoding/base64"
	"encoding/json"
	"io"
	"net/http"
	"strconv"
	"strings"
	"testing"
	"time"

	"localpass/core"
)

// 本地接口的端到端验证（真起 HTTP 服务，不走 handler 直调）：
// 没 domain 一律 400（不能整库拉走），带 domain 只返回同站条目。
func TestLocalAPIPasswordsRequiresDomain(t *testing.T) {
	app := newUnlockedApp(t, nil)
	if err := app.AddPassword(core.PasswordItem{
		Type: "password", Title: "ex", URL: "https://example.com", Username: "alice", Password: "pw",
	}); err != nil {
		t.Fatalf("新增条目失败: %v", err)
	}
	if err := app.server.Start("127.0.0.1:0"); err != nil {
		t.Fatalf("启动本地服务失败: %v", err)
	}
	defer app.server.Stop()

	base := "http://" + app.server.Addr() + "/api/passwords"
	client := &http.Client{Timeout: 3 * time.Second}

	var callSeq byte
	// 数据接口现在只有密文可用：明文请求会被 426 挡住，所以测试也要走加密通道
	ch, err := core.NewChannel(app.extensionToken())
	if err != nil {
		t.Fatalf("构造加密通道失败: %v", err)
	}

	get := func(url string, headers map[string]string) (int, []core.PasswordItem) {
		req, err := http.NewRequest("GET", url, nil)
		if err != nil {
			t.Fatalf("构造请求失败: %v", err)
		}
		for k, v := range headers {
			req.Header.Set(k, v)
		}
		// 只有带令牌的请求才需要加密头；其余测量的是准入拒绝，先让它被 401/403 拦住
		var reqNonce []byte
		if _, ok := headers["X-LocalPass-Token"]; ok {
			// 每个请求换一个 nonce：服务端有防重放，重复用会被 400
			callSeq++
			reqNonce = make([]byte, 12)
			copy(reqNonce, []byte("nonce-000000"))
			reqNonce[11] = byte(callSeq)
			req.Header.Set("X-LP-Enc", "v1")
			req.Header.Set("X-LP-Nonce", base64.RawURLEncoding.EncodeToString(reqNonce))
			req.Header.Set("X-LP-Ts", strconv.FormatInt(time.Now().Unix(), 10))
		}
		resp, err := client.Do(req)
		if err != nil {
			t.Fatalf("请求失败 %s: %v", url, err)
		}
		defer resp.Body.Close()
		body, _ := io.ReadAll(resp.Body)
		if resp.Header.Get("X-LP-Enc") != "" && len(body) > 0 {
			sealed, derr := base64.RawURLEncoding.DecodeString(strings.TrimSpace(string(body)))
			if derr == nil {
				resNonce, _ := base64.RawURLEncoding.DecodeString(resp.Header.Get("X-LP-Nonce"))
				if plain, oerr := ch.OpenResponse(reqNonce, resNonce, sealed); oerr == nil {
					body = plain
				}
			}
		}
		var items []core.PasswordItem
		_ = json.Unmarshal(body, &items)
		return resp.StatusCode, items
	}

	tok := app.extensionToken()
	if tok == "" {
		t.Fatal("应自动生成扩展访问令牌")
	}
	ext := map[string]string{"X-LocalPass-Token": tok, "Origin": "chrome-extension://localtest"}

	// 安全边界：没有令牌、或来源是网页，都不许读数据
	if code, _ := get(base+"?domain=example.com", nil); code != http.StatusUnauthorized {
		t.Fatalf("缺令牌应 401，实际 %d", code)
	}
	if code, _ := get(base+"?domain=example.com", map[string]string{"X-LocalPass-Token": tok, "Origin": "https://evil.example"}); code != http.StatusForbidden {
		t.Fatalf("网页来源应 403，实际 %d", code)
	}

	if code, _ := get(base, ext); code != http.StatusBadRequest {
		t.Fatalf("不带 domain 应返回 400，实际 %d", code)
	}
	if code, items := get(base+"?domain=example.com", ext); code != 200 || len(items) != 1 {
		t.Fatalf("同站查询应返回 1 条，实际 %d / %d 条", code, len(items))
	}
	if code, items := get(base+"?domain=evil-example.com", ext); code != 200 || len(items) != 0 {
		t.Fatalf("相似域名不应命中条目，实际 %d / %d 条", code, len(items))
	}
	// 公共后缀不能当查询条件
	if code, items := get(base+"?domain=com", ext); code != 200 || len(items) != 0 {
		t.Fatalf("?domain=com 不应返回条目，实际 %d / %d 条", code, len(items))
	}
}
