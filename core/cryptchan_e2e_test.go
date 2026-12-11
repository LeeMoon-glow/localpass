package core

import (
	"net/http"
	"net/http/httptest"
	"os/exec"
	"strings"
	"testing"
)

// 跨语言端到端：真实的 Go 服务 + 扩展侧真实的加密实现（browser-extension/test/live.mjs）。
//
// 单元测试只能证明「我自己加的解密得开」；这条用扩展的代码去连服务，
// 才能证明 background.js 的 importScripts / 派生参数 / base64url 变体真的对得上。
func TestEncryptedChannelWithExtensionClient(t *testing.T) {
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("未安装 node，跳过跨语言端到端测试")
	}

	const token = "e2e-token-0123456789"
	var added []PasswordItem
	s := NewLocalServer(
		func() ([]PasswordItem, error) {
			return []PasswordItem{{ID: "1", Type: "password", URL: "https://a.com", Username: "bob", Password: "pw-1"}}, nil
		},
		func(item PasswordItem) error { added = append(added, item); return nil },
		nil,
	)
	s.TokenFunc = func() string { return token }
	if err := s.Start("127.0.0.1:0"); err != nil {
		t.Fatalf("启动服务失败: %v", err)
	}
	defer s.Stop()

	addr := s.Addr()
	cmd := exec.Command(node, "browser-extension/test/live.mjs", "http://"+addr, token)
	cmd.Dir = ".." // 仓库根目录
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("扩展客户端执行失败: %v\n%s", err, out)
	}
	text := string(out)
	t.Logf("客户端输出:\n%s", text)

	for _, want := range []string{
		"GET 200 encrypted=true",  // 读接口的解密结果正常
		"pw-1",                    // 敏感值确实解出来了
		"POST 200 encrypted=true", // 写入接口的解密结果正常
		"REPLAY 400",              // 重放被拒
		"重放",                      // 拒绝原因可读
	} {
		if !strings.Contains(text, want) {
			t.Fatalf("输出缺少 %q\n%s", want, text)
		}
	}

	if len(added) != 1 || added[0].Username != "alice" || added[0].Password != "pw-e2e" {
		t.Fatalf("写入回调收到的数据不对: %+v", added)
	}

	// 明文请求（老扩展）应被 426 拦住：证明加密不是可选项
	h := s.secure(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { t.Fatal("明文不应到达业务层") }))
	req := httptest.NewRequest("GET", "/api/passwords?domain=a.com", nil)
	req.Header.Set("X-LocalPass-Token", token)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusUpgradeRequired {
		t.Fatalf("明文请求应 426，实际 %d", rec.Code)
	}
}
