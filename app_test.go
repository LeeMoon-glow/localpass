package main

import (
	"bytes"
	"context"
	"encoding/binary"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"encoding/json"

	"net/http"

	"net/http/httptest"

	"localpass/core"
)

func newTestApp(t *testing.T) *App {
	t.Helper()
	dir := t.TempDir()
	cfg := &core.Config{DeviceID: "test-dev", MultiSync: map[string]map[string]string{}}
	return &App{
		configPath: filepath.Join(dir, "config.json"),
		config:     cfg,
		vaultPath:  filepath.Join(dir, "vault.dat"),
		activeKey:  make([]byte, 32),
		vaultKey:   &core.VaultKey{DEK: make([]byte, 32), Salt: core.LegacySalt},
		vault:      core.NewEmptyVault(),
		syncMgr:    core.NewSyncManager(cfg, filepath.Join(dir, "config.json"), filepath.Join(dir, "vault.dat")),
	}
}

// 两个“空网址空账号”条目绝不能合并成一条。
func TestAddEmptyKeyNoMerge(t *testing.T) {
	a := newTestApp(t)
	if err := a.AddPassword(core.PasswordItem{Title: "N1", Password: "p1"}); err != nil {
		t.Fatal(err)
	}
	if err := a.AddPassword(core.PasswordItem{Title: "N2", Password: "p2"}); err != nil {
		t.Fatal(err)
	}
	items, err := a.GetPasswords()
	if err != nil {
		t.Fatal(err)
	}
	if len(items) != 2 {
		t.Fatalf("空键条目不应合并，得 %d 条", len(items))
	}
}

// 收藏粘性：扩展/新建合并路径的零值 false 不能取消已收藏；true 可以置顶。
func TestMergeIncomingStickyStar(t *testing.T) {
	a := newTestApp(t)
	if err := a.AddPassword(core.PasswordItem{
		Title: "GH", Username: "alice", Password: "p1",
		URL: "https://github.com", IsFavorite: true,
	}); err != nil {
		t.Fatal(err)
	}
	// 同账号新密码，IsFavorite 零值 → 收藏必须保留。
	if err := a.AddPassword(core.PasswordItem{
		Username: "alice", Password: "p2", URL: "https://github.com",
	}); err != nil {
		t.Fatal(err)
	}
	items, _ := a.GetPasswords()
	if len(items) != 1 {
		t.Fatalf("同账号应合并，得 %d 条", len(items))
	}
	if !items[0].IsFavorite {
		t.Fatal("合并丢失了收藏状态")
	}
	if items[0].Password != "p2" {
		t.Fatalf("密码未更新，得 %q", items[0].Password)
	}
	if len(items[0].Versions) != 2 {
		t.Fatalf("合并应留痕，得 %d 个版本", len(items[0].Versions))
	}
}

// 无差异更新必须是 no-op：不写新版本、不碰文件。
func TestUpdateNoOpSkipsSave(t *testing.T) {
	a := newTestApp(t)
	if err := a.AddPassword(core.PasswordItem{
		Title: "GH", Username: "alice", Password: "p1", URL: "https://github.com",
	}); err != nil {
		t.Fatal(err)
	}
	items, _ := a.GetPasswords()
	before, _ := os.ReadFile(a.vaultPath)
	versBefore := len(items[0].Versions)
	opsBefore := len(a.vault.OpLog)
	// 原样再提交一次。
	if err := a.UpdatePassword(items[0]); err != nil {
		t.Fatal(err)
	}
	after, _ := os.ReadFile(a.vaultPath)
	if string(before) != string(after) {
		t.Fatal("no-op 更新不应重写文件")
	}
	cur, _ := a.GetPasswords()
	if len(cur[0].Versions) != versBefore || len(a.vault.OpLog) != opsBefore {
		t.Fatal("no-op 更新不应产生版本/OpLog")
	}
}

// 同一份 CSV 导两次：不产生重复条目，第二次无变化。
func TestImportCSVIdempotent(t *testing.T) {
	a := newTestApp(t)
	csv := "name,url,username,password\nGitHub,https://github.com,alice,secret1\n"
	if _, err := a.ImportCSV(csv); err != nil {
		t.Fatal(err)
	}
	items, _ := a.GetPasswords()
	if len(items) != 1 {
		t.Fatalf("首次导入应 1 条，得 %d", len(items))
	}
	before, _ := os.ReadFile(a.vaultPath)
	if _, err := a.ImportCSV(csv); err != nil {
		t.Fatal(err)
	}
	items2, _ := a.GetPasswords()
	if len(items2) != 1 {
		t.Fatalf("重复导入不应产生重复，得 %d 条", len(items2))
	}
	after, _ := os.ReadFile(a.vaultPath)
	if string(before) != string(after) {
		t.Fatal("完全相同的重复导入不应重写文件")
	}
	// 密码变更的导入应合并并留痕。
	csv2 := "name,url,username,password\nGitHub,https://github.com,alice,secret2\n"
	if _, err := a.ImportCSV(csv2); err != nil {
		t.Fatal(err)
	}
	items3, _ := a.GetPasswords()
	if len(items3) != 1 || items3[0].Password != "secret2" {
		t.Fatalf("导入的新密码应合并，得 %+v", items3)
	}
	if len(items3[0].Versions) != 2 {
		t.Fatalf("导入合并应留痕，得 %d 个版本", len(items3[0].Versions))
	}
}

// 并发写入与读取不应 race、不丢版本（go test -race 验证）。
func TestConcurrentWrites(t *testing.T) {
	a := newTestApp(t)
	if err := a.AddPassword(core.PasswordItem{
		Title: "Base", Username: "u", Password: "p0", URL: "https://e.com",
	}); err != nil {
		t.Fatal(err)
	}
	done := make(chan struct{})
	go func() {
		defer close(done)
		for i := 0; i < 20; i++ {
			_, _ = a.GetPasswords()
			_, _ = a.GetItemHistory("", 0, 10)
		}
	}()
	for i := 0; i < 20; i++ {
		items, err := a.GetPasswords()
		if err != nil || len(items) != 1 {
			t.Fatalf("并发读写异常: %v %d", err, len(items))
		}
		next := items[0]
		next.Notes = "n"
		_ = a.UpdatePassword(next)
	}
	<-done
	items, _ := a.GetPasswords()
	if len(items) != 1 || len(items[0].Versions) < 2 {
		t.Fatalf("并发后数据异常: %+v", items)
	}
}

// 界面只能拿到脱敏令牌：完整值不许经 Wails 绑定进渲染进程。
func TestMaskExtensionToken(t *testing.T) {
	full := "0123456789abcdef0123456789abcdef0123456789abcdef"
	masked := maskExtensionToken(full)
	if masked == full {
		t.Fatal("脱敏结果与原文一致")
	}
	if len(masked) >= len(full) {
		t.Fatalf("脱敏后长度未收敛: %q", masked)
	}
	if !strings.HasPrefix(masked, "0123") || !strings.HasSuffix(masked, "cdef") {
		t.Fatalf("应保留首尾各 4 位: %q", masked)
	}
	if strings.Contains(masked, full[10:38]) {
		t.Fatalf("中段泄漏: %q", masked)
	}
	if maskExtensionToken("") != "" {
		t.Fatal("空令牌应返回空串")
	}
	if short := maskExtensionToken("short"); strings.Contains(short, "short") {
		t.Fatalf("短令牌不应回显: %q", short)
	}
}

// GetExtensionTokenMasked 必须与完整令牌不同，且 Full 值不出现在返回里。
func TestGetExtensionTokenMaskedFromConfig(t *testing.T) {
	a := &App{config: &core.Config{ExtensionToken: "abcdef0123456789abcdef0123456789abcdef0123456789"}}
	got, err := a.GetExtensionTokenMasked()
	if err != nil {
		t.Fatal(err)
	}
	if got == a.config.ExtensionToken {
		t.Fatal("接口返回了完整令牌")
	}
	if !strings.Contains(got, "…") {
		t.Fatalf("应为省略式脱敏: %q", got)
	}
}

// 后台服务模式 / 未完成 startup 时不能调剪贴板：Wails 取不到 frontend 会 log.Fatalf 退出进程。
func TestCopyExtensionTokenWithoutFrontend(t *testing.T) {
	a := &App{config: &core.Config{ExtensionToken: "abcdef0123456789abcdef0123456789abcdef0123456789"}}

	if _, err := a.CopyExtensionToken(); err == nil {
		t.Fatal("ctx 为 nil 时应返回错误而不是调用剪贴板")
	}

	// 有 ctx 但其中没有 frontend 句柄（服务模式即这种情况）
	a.ctx = context.Background()
	if _, err := a.CopyExtensionToken(); err == nil {
		t.Fatal("缺少 frontend 句柄时应返回错误")
	}
	if a.clipboardReady() {
		t.Fatal("clipboardReady 误判为可用")
	}
}

// 导出扩展必须连子目录一起写：图标在 icons/ 下，早先只复制顶层会丢图标。
func TestWriteExtensionFilesIncludesIcons(t *testing.T) {
	dir := t.TempDir()
	if err := writeExtensionFiles(dir); err != nil {
		t.Fatal(err)
	}
	for _, rel := range []string{"manifest.json", "popup.html", "popup.js", "icons/16.png", "icons/128.png"} {
		p := filepath.Join(dir, rel)
		st, err := os.Stat(p)
		if err != nil {
			t.Fatalf("缺少 %s: %v", rel, err)
		}
		if st.Size() == 0 {
			t.Fatalf("%s 是空文件", rel)
		}
	}
	// manifest 里必须真的声明了图标，否则浏览器仍用默认拼图
	raw, err := os.ReadFile(filepath.Join(dir, "manifest.json"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(raw), "icons/16.png") || !strings.Contains(string(raw), "default_icon") {
		t.Fatal("manifest 未声明图标")
	}
}

// iframe 里的登录表单必须能被读到：内容脚本注入所有框架、弹窗按所有框架取。
// 少任何一个，路由器/企业后台这类嵌 frame 的登录页就永远是「没找到已填写的密码框」。
func TestExtensionCoversIframes(t *testing.T) {
	manifest, err := extensionFS.ReadFile("browser-extension/manifest.json")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(manifest), `"all_frames": true`) {
		t.Fatal("manifest 的 content_scripts 未声明 all_frames")
	}

	popup, err := extensionFS.ReadFile("browser-extension/popup.js")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(popup), "allFrames: true") {
		t.Fatal("弹窗读取页面时未覆盖所有 frame")
	}

	cs, err := extensionFS.ReadFile("browser-extension/content_script.js")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(cs), "FRAME_CRED") {
		t.Fatal("子框架抓到的凭据没有转给顶层")
	}
}

// 内网后台的「登录」常常是 <div class="login-btn"> / <img onclick>，不是 <button>。
// 选择器一旦退回只认 button/a/.btn，这些站点就既不提示也存不进。
func TestExtensionDetectsNonButtonLogin(t *testing.T) {
	cs, err := extensionFS.ReadFile("browser-extension/content_script.js")
	if err != nil {
		t.Fatal(err)
	}
	body := string(cs)
	for _, want := range []string{`[class*="login"]`, `[class*="btn"]`, `input[type="image"]`} {
		if !strings.Contains(body, want) {
			t.Fatalf("登录按钮识别缺少 %s", want)
		}
	}
	if !strings.Contains(body, "LP_DIAG") {
		t.Fatal("缺少诊断消息处理")
	}

	popup, err := extensionFS.ReadFile("browser-extension/popup.js")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(popup), "diag-run") {
		t.Fatal("弹窗缺少诊断入口")
	}
}

// 内网后台登录成功后整页重载、密码框被清空，页面上再查不到任何东西。
// 这时唯一的凭据副本是内容脚本的 sessionStorage 暂存：弹窗必须能取到它，
// 并且页面里要有角标提示（弹窗本身会被站点重绘干掉）。
func TestExtensionPendingRecoveryPath(t *testing.T) {
	cs, err := extensionFS.ReadFile("browser-extension/content_script.js")
	if err != nil {
		t.Fatal(err)
	}
	body := string(cs)
	for _, want := range []string{"LP_TAKE_PENDING", "LP_CLEAR_PENDING", "PENDING_STATE", "notifyPending"} {
		if !strings.Contains(body, want) {
			t.Fatalf("内容脚本缺少 %s", want)
		}
	}

	bg, err := extensionFS.ReadFile("browser-extension/background.js")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(bg), "setBadgeText") {
		t.Fatal("后台未实现角标提示")
	}

	popup, err := extensionFS.ReadFile("browser-extension/popup.js")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(popup), "LP_TAKE_PENDING") {
		t.Fatal("弹窗未接入登录暂存兜底")
	}
}

// 保存确认框统一贴右侧、且不做全屏遮罩：
// 居中模态会把整页压暗、视觉上像「页面被锁住」，用户以为网站不能点了。
func TestSaveDialogIsRightRailWithoutOverlay(t *testing.T) {
	cs, err := extensionFS.ReadFile("browser-extension/content_script.js")
	if err != nil {
		t.Fatal(err)
	}
	body := string(cs)

	if strings.Contains(body, "inset:0;display:flex;align-items:center;justify-content:center;pointer-events:none;background:rgba(0,0,0,0.35)") {
		t.Fatal("确认框仍是带遮罩的居中模态")
	}
	// 右栏 = 宿主（固定右上角）里的普通竖向流，不再自己定位，
	// 这样多张确认框才能「依次弹出」而不是叠在同一坐标。
	for _, want := range []string{"'flex-direction:column'", "'align-items:flex-end'", "'background:transparent'", "'pointer-events:none'"} {
		if !strings.Contains(body, want) {
			t.Fatalf("右栏布局缺少 %s", want)
		}
	}
	if strings.Contains(body, "wrap.style.cssText = [\n    'position:fixed'") {
		t.Fatal("确认框又自己 fixed 定位了，多张会重叠")
	}
	if !strings.Contains(body, "pointer-events: auto;") {
		t.Fatal("卡片本身必须可点")
	}
	// 同一凭据 5 秒内只允许一张卡，避免 blur/click 双路各弹一张
	if !strings.Contains(body, "lastOfferedHash") || !strings.Contains(body, "lastOfferedAt") {
		t.Fatal("缺少同凭据重复弹卡的去重")
	}
}

// 右侧停靠的卡片要长得像标准模态：标题栏 + 右上角 × + 独立按钮区；
// × / Esc 只收起 UI，不能替用户做决定（暂存要留着）。
func TestSaveDialogModalChrome(t *testing.T) {
	cs, err := extensionFS.ReadFile("browser-extension/content_script.js")
	if err != nil {
		t.Fatal(err)
	}
	body := string(cs)
	for _, want := range []string{`id="lp-x"`, "border-bottom:1px solid rgba(255,255,255,0.08)", "onKey", "'Escape'"} {
		if !strings.Contains(body, want) {
			t.Fatalf("模态外观缺少 %s", want)
		}
	}
	// × 的处理器必须只 close，不能落到 onDeny（否则会清暂存 + 标记已处理）
	if strings.Contains(body, "dialog.querySelector('#lp-x').onclick = () => { stopTimer(); close(); onDeny(); }") {
		t.Fatal("× 不应等同于「不保存」")
	}
}

// 确认框要 10 秒倒计时后自动收起，且倒计时必须可见（不能静悄悄消失），
// 收起后暂存与角标仍在，点开图标可以补存。
func TestSaveDialogCountdownAutoclose(t *testing.T) {
	cs, err := extensionFS.ReadFile("browser-extension/content_script.js")
	if err != nil {
		t.Fatal(err)
	}
	body := string(cs)
	if strings.Contains(body, "timeoutMs: 45000") {
		t.Fatal("确认框又回到 45 秒")
	}
	if strings.Count(body, "timeoutMs: 10000") < 4 {
		t.Fatal("保存与三处通行密钥弹窗都应显式 10 秒倒计时")
	}
	if !strings.Contains(body, `id="lp-countdown"`) {
		t.Fatal("缺少可见的倒计时读数")
	}
	if !strings.Contains(body, "setInterval") {
		t.Fatal("倒计时应按秒刷新")
	}
}

// 通行密钥的确认框复用了保存密码那个弹窗，按钮文案必须跟着场景走。
// 之前写死「不保存 / 保存」，用户看到「是否使用密钥登录」配一对「保存」按钮，语义完全错位。
func TestPasskeyDialogUsesSceneLabels(t *testing.T) {
	cs, err := extensionFS.ReadFile("browser-extension/content_script.js")
	if err != nil {
		t.Fatal(err)
	}
	body := string(cs)

	if !strings.Contains(body, `opts.confirmLabel || "保存"`) || !strings.Contains(body, `opts.cancelLabel || "不保存"`) {
		t.Fatal("按钮文案没有做成可配置，通行密钥场景会继续显示「保存」")
	}
	for _, want := range []string{"confirmLabel: \"创建\"", "confirmLabel: \"使用此密钥\"", "confirmLabel: \"转交系统\"", "cancelLabel: \"取消\""} {
		if !strings.Contains(body, want) {
			t.Fatalf("通行密钥场景缺少文案 %s", want)
		}
	}
	// 通行密钥弹窗被 × / Esc 关掉时必须回传取消，否则页面会一直等 WebAuthn 结果
	if strings.Count(body, "onDismiss: () => window.postMessage") < 3 {
		t.Fatal("通行密钥弹窗的 × / Esc 没有回传取消")
	}
	// 选择器弹窗不能再靠 rAF 进场（后台标签页会暂停 rAF，等于永远不可见）
	if strings.Contains(body, "requestAnimationFrame(() => {\n    dialog.style.opacity") {
		t.Fatal("Passkey 选择器又用 rAF 做进场动画")
	}
}

// 内容脚本与页面注入脚本会跑在 http://192.168.x.x 这类不安全上下文里，
// 那里没有 crypto.randomUUID / crypto.subtle。之前 saveCredential 直接调用 randomUUID，
// 内网页面上点「保存」就抛 TypeError，请求发不到桌面端，日志和密码库里都不会留下任何记录。
// 这两个文件里每一次 randomUUID 调用都必须带存在性判断（见 newItemId / lpReqId）。
func TestExtensionPageScriptsAvoidSecureContextOnlyAPIs(t *testing.T) {
	for _, name := range []string{"content_script.js", "webauthn_inject.js"} {
		raw, err := extensionFS.ReadFile("browser-extension/" + name)
		if err != nil {
			t.Fatal(err)
		}
		body := string(raw)
		if strings.Contains(body, "crypto.subtle") {
			t.Fatalf("%s 使用了 crypto.subtle：它在普通 HTTP 页面上不可用，应放到 background.js", name)
		}
		calls := strings.Count(body, "crypto.randomUUID()")
		guards := strings.Count(body, `typeof crypto.randomUUID === "function"`)
		if calls != guards {
			t.Fatalf("%s 有 %d 处 crypto.randomUUID() 调用、%d 处存在性判断：不安全上下文里会抛 TypeError", name, calls, guards)
		}
		if calls == 0 {
			t.Fatalf("%s 未生成请求/条目 ID", name)
		}
	}
}

// README 默认英文，且两份文档顶部都能互相切换。
// 国际用户从仓库首页进来先看到英文；中文用户点一下就到中文版，不用翻到页脚找语言链接。
func TestReadmeHasLanguageSwitch(t *testing.T) {
	en, err := os.ReadFile("README.md")
	if err != nil {
		t.Fatal(err)
	}
	zh, err := os.ReadFile("README.zh-CN.md")
	if err != nil {
		t.Fatalf("缺少中文 README：%v", err)
	}

	enBody, zhBody := string(en), string(zh)
	if !strings.Contains(enBody, "README.zh-CN.md") {
		t.Fatal("README.md 顶部缺少指向中文版的链接")
	}
	if !strings.Contains(zhBody, "README.md") {
		t.Fatal("README.zh-CN.md 顶部缺少指向英文版的链接")
	}
	// 切换入口必须在正文之前，翻到页脚就失去意义了
	enIdx, zhIdx := strings.Index(enBody, "README.zh-CN.md"), strings.Index(zhBody, "README.md")
	if enIdx > 2000 {
		t.Fatal("README.md 的语言切换不在头部")
	}
	if zhIdx > 2000 {
		t.Fatal("README.zh-CN.md 的语言切换不在头部")
	}
	// 英文版不应整篇还是中文
	han := func(s string) int {
		n := 0
		for _, r := range s {
			if r >= 0x4e00 && r <= 0x9fa5 {
				n++
			}
		}
		return n
	}
	if han(enBody) > han(zhBody)/4 {
		t.Fatalf("README.md 中文占比过高（%d 字），像是没翻译", han(enBody))
	}
}

// 聚焦账号框也必须弹出填充菜单。
// 以前只有「账号框所在的 <form> 里有 input[type="password"]」才提示：没有 <form> 的登录框、
// 手机号输入框（type="tel"）、密码框 type 由脚本设置的页面，点账号框都没反应，账号填不进去。
// 这些页面结构没法在 Go 里构造，这里守住的是识别规则本身：不依赖 <form>、不依赖属性选择器、覆盖 tel。
func TestExtensionOffersFillOnUsernameField(t *testing.T) {
	cs, err := extensionFS.ReadFile("browser-extension/content_script.js")
	if err != nil {
		t.Fatal(err)
	}
	body := string(cs)

	for _, want := range []string{"function scopeWithPassword", "function isTextField", "function passwordFields", "function usernameFieldBefore"} {
		if !strings.Contains(body, want) {
			t.Fatalf("内容脚本缺少登录字段识别函数 %s", want)
		}
	}
	// 账号框类型必须包含 tel
	if !strings.Contains(body, `t === 'tel'`) {
		t.Fatal("账号框识别未覆盖 type=tel（手机号登录）")
	}
	// 属性选择器找不到脚本设置 type 的密码框，内容脚本里不应再出现
	if strings.Contains(body, `input[type="password"]`) && strings.Count(body, `input[type="password"]`) > 1 {
		t.Fatal("内容脚本仍在用 input[type=\"password\"] 属性选择器查找密码框")
	}
	// 触发入口必须经过 scopeWithPassword，而不是直接要求 <form>
	i := strings.Index(body, "function handleFocus")
	if i < 0 {
		t.Fatal("找不到 handleFocus")
	}
	end := strings.Index(body[i:], "\nfunction ")
	if end < 0 {
		t.Fatal("handleFocus 之后没有其它函数，无法界定范围")
	}
	handler := body[i : i+end]
	if !strings.Contains(handler, "scopeWithPassword") {
		t.Fatal("聚焦账号框时未按登录区域查找密码框")
	}
	if strings.Contains(handler, "closest('form')") {
		t.Fatal("聚焦账号框仍强制要求外层 <form>")
	}
	// 填充时账号要写进触发的那个框
	if !strings.Contains(body, "if (isTextField(trigger)) userInp = trigger;") {
		t.Fatal("从账号框触发填充时没有填充当前账号框")
	}
}

// 托盘图标就是应用图标本身：macOS/Linux 用 64×64 的 PNG 派生版，Windows 用现成的 .ico。
// 这条断言盯的是 go:embed 路径（放在 main 包里），能挡住「路径写错导致图标为空」
// 和「把 PNG 传给 Windows」这类问题。选择逻辑在 internal/tray 里单独测。
func TestTrayIconsEmbedded(t *testing.T) {
	png := trayIconPNG
	if len(png) < 24 || !bytes.Equal(png[:8], []byte{0x89, 'P', 'N', 'G', 0x0d, 0x0a, 0x1a, 0x0a}) {
		t.Fatalf("macOS 托盘图标不是有效 PNG（%d 字节）", len(png))
	}
	// PNG 的 IHDR 紧跟在 8 字节签名 + 4 字节长度 + 4 字节类型之后
	w := binary.BigEndian.Uint32(png[16:20])
	h := binary.BigEndian.Uint32(png[20:24])
	if w != 64 || h != 64 {
		t.Fatalf("托盘 PNG 应为 64×64，实际 %d×%d", w, h)
	}

	ico := trayIconICO
	if len(ico) < 6 || ico[0] != 0 || ico[1] != 0 || ico[2] != 1 || ico[3] != 0 {
		t.Fatalf("Windows 托盘图标不是 ICO（%d 字节）", len(ico))
	}
	if bytes.Equal(png, ico) {
		t.Fatal("两个平台不应拿到同一份图标字节")
	}
}

// ---- 更新检查（App 层） ----

func TestMarkNotifiedOnlyOncePerVersion(t *testing.T) {
	updateMu.Lock()
	lastNotifiedVer = ""
	updateMu.Unlock()

	if !markNotified("2.2.1") {
		t.Fatal("首次发现新版本应提醒")
	}
	if markNotified("2.2.1") {
		t.Fatal("同一版本不该重复提醒")
	}
	if !markNotified("2.2.2") {
		t.Fatal("更新的版本应再提醒一次")
	}
	if markNotified("") {
		t.Fatal("空版本号不该提醒")
	}
}

func TestDownloadUpdateRequiresNewVersion(t *testing.T) {
	// 假 GitHub：最新版本与本机相同
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{"tag_name": "v2.2.0", "html_url": "https://x"})
	}))
	defer srv.Close()

	a := &App{updater: core.NewUpdateChecker("2.2.0")}
	a.updater.BaseURL = srv.URL
	if _, err := a.DownloadUpdate(); err == nil || !strings.Contains(err.Error(), "最新版本") {
		t.Fatalf("没有新版本时应直接拒绝下载，实际 %v", err)
	}
}

func TestDownloadUpdateSurfacesCheckError(t *testing.T) {
	a := &App{updater: core.NewUpdateChecker("2.2.0")}
	a.updater.BaseURL = "http://127.0.0.1:1" // 必然连不上
	_, err := a.DownloadUpdate()
	if err == nil || !strings.Contains(err.Error(), "检查更新失败") {
		t.Fatalf("查询失败时应带回原因，而不是「已是最新版本」：%v", err)
	}
}

func TestStartUpdateCheckRespectsEnv(t *testing.T) {
	t.Setenv("LOCALPASS_NO_UPDATE_CHECK", "1")
	a := &App{updater: core.NewUpdateChecker("2.2.0")}
	a.updater.BaseURL = "http://127.0.0.1:1"
	// 关闭时不应启动 goroutine，也不该 panic（ctx 为 nil）
	a.startUpdateCheck()
}
