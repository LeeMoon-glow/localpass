package core

import (
	"bufio"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"time"
)

// 更新检查：读 GitHub Releases 的 latest，与本机版本比较，给出「有没有新版本」。
//
// 几个刻意的取舍：
//   - 只认非预发布版本。`/releases/latest` 本身会跳过 draft 与 prerelease，
//     这样 beta 不会被推给所有人。
//   - 失败不抛给界面调用方：更新检查是「有则提醒」，网络不通、被墙、GitHub
//     限流都属于正常情况，返回 Error 字段由界面决定要不要显示，不打断任何操作。
//   - 结果缓存 10 分钟：用户连点「检查更新」不该把匿名配额（60 次/小时/IP）打光。

const (
	// UpdateRepo 是发行版来源。写死而不做成配置：
	// 换仓库意味着资产命名与签名策略一起换，可配只会让人配错。
	UpdateRepo = "LeeMoon-glow/localpass"

	updateCacheTTL = 10 * time.Minute
	updateTimeout  = 12 * time.Second
	// updateDownloadTimeout 给安装包单独放长：十几 MB 在慢网下要几分钟，
	// 用查询用的 12 秒去卡下载必然失败（实测这边下行只有 ~35KB/s）。
	updateDownloadTimeout = 15 * time.Minute
	// updateMaxBytes 是单个资产的大小上限，防止异常响应把磁盘写满。
	updateMaxBytes = 300 << 20
	// updateNotesLimit 是 Release 正文截断长度：整篇 thousands 字塞进界面没有意义。
	updateNotesLimit = 4000
)

// UpdateAsset 是一个可下载的发布资产。
type UpdateAsset struct {
	Name string `json:"name"`
	URL  string `json:"url"`
	Size int64  `json:"size"`
}

// UpdateInfo 是「有没有新版本」的完整答案，直接给界面用。
type UpdateInfo struct {
	Current     string        `json:"current"`
	Latest      string        `json:"latest"`
	HasUpdate   bool          `json:"hasUpdate"`
	Name        string        `json:"name"`
	Notes       string        `json:"notes"`
	PageURL     string        `json:"pageUrl"`
	PublishedAt string        `json:"publishedAt"`
	Assets      []UpdateAsset `json:"assets"`
	CheckedAt   int64         `json:"checkedAt"`
	// Error 非空表示这次没查成（网络/限流/解析），HasUpdate 一定为 false。
	Error string `json:"error"`
	// Disabled 表示用户通过环境变量彻底关掉了检查。
	Disabled bool `json:"disabled"`
}

// UpdateDownload 是一次下载的结果。
type UpdateDownload struct {
	Version   string `json:"version"`
	Path      string `json:"path"`
	AssetName string `json:"assetName"`
	Size      int64  `json:"size"`
	// Verified 表示与 Release 里的 SHA256SUMS 对上了。
	// 校验和来自同一 Release，能挡住传输损坏与半截文件，但不是防篡改的信任根。
	Verified bool `json:"verified"`
}

// UpdateChecker 查询并缓存发行版信息。
//
// BaseURL / Client / Now 都是可替换的，测试用 httptest 指向假服务，
// 不必联网也不需要桩掉 crypto 之类的东西。
type UpdateChecker struct {
	Current string
	Repo    string
	BaseURL string
	Client  *http.Client
	Now     func() time.Time
	// OnProgress 下载进度回调（已收字节、总字节；总长未知时为 0），可为 nil。
	// 用回调而不是事件，是为了让 core 不依赖 Wails 运行时，测试也直接可断言。
	OnProgress func(received, total int64)

	mu       sync.Mutex
	cached   UpdateInfo
	cachedAt time.Time
	hasCache bool
}

// NewUpdateChecker 构造检查器。current 传 appVersion。
func NewUpdateChecker(current string) *UpdateChecker {
	return &UpdateChecker{
		Current: current,
		Repo:    UpdateRepo,
		BaseURL: "https://api.github.com",
		Client:  &http.Client{Timeout: updateTimeout},
		Now:     time.Now,
	}
}

// UpdateCheckDisabled 是否通过环境变量关掉了更新检查。
//
// 服务模式、CI、内网部署都可能需要彻底静默：这里给一个明确开关，
// 而不是让用户去断网。
func UpdateCheckDisabled() bool {
	v := strings.TrimSpace(os.Getenv("LOCALPASS_NO_UPDATE_CHECK"))
	return v == "1" || strings.EqualFold(v, "true")
}

// Check 查询最新版本。force 为 false 时命中 10 分钟缓存。
func (c *UpdateChecker) Check(force bool) UpdateInfo {
	if c == nil {
		return UpdateInfo{Error: "更新检查未初始化"}
	}
	if UpdateCheckDisabled() {
		return UpdateInfo{Current: c.Current, Disabled: true}
	}

	now := c.now()

	c.mu.Lock()
	if !force && c.hasCache && now.Sub(c.cachedAt) < updateCacheTTL {
		info := c.cached
		c.mu.Unlock()
		return info
	}
	c.mu.Unlock()

	info := c.fetch()

	c.mu.Lock()
	// 失败结果也缓存：断网时连点按钮不该每次都等满超时。
	c.cached = info
	c.cachedAt = now
	c.hasCache = true
	c.mu.Unlock()

	return info
}

func (c *UpdateChecker) now() time.Time {
	if c.Now != nil {
		return c.Now()
	}
	return time.Now()
}

// releasePayload 只取用得到的字段。
type releasePayload struct {
	TagName     string `json:"tag_name"`
	Name        string `json:"name"`
	Body        string `json:"body"`
	HTMLURL     string `json:"html_url"`
	PublishedAt string `json:"published_at"`
	Draft       bool   `json:"draft"`
	Prerelease  bool   `json:"prerelease"`
	Assets      []struct {
		Name               string `json:"name"`
		BrowserDownloadURL string `json:"browser_download_url"`
		Size               int64  `json:"size"`
	} `json:"assets"`
}

func (c *UpdateChecker) fetch() UpdateInfo {
	base := strings.TrimRight(c.BaseURL, "/")
	repo := c.Repo
	if repo == "" {
		repo = UpdateRepo
	}
	url := fmt.Sprintf("%s/repos/%s/releases/latest", base, repo)

	info := UpdateInfo{Current: c.Current, CheckedAt: c.now().UnixMilli()}

	ctx, cancel := context.WithTimeout(context.Background(), updateTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		info.Error = "构造请求失败：" + err.Error()
		return info
	}
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("X-GitHub-Api-Version", "2022-11-28")
	req.Header.Set("User-Agent", "LocalPass/"+c.Current)

	client := c.Client
	if client == nil {
		client = &http.Client{Timeout: updateTimeout}
	}
	resp, err := client.Do(req)
	if err != nil {
		info.Error = "无法连接更新服务：" + err.Error()
		return info
	}
	defer resp.Body.Close()

	switch {
	case resp.StatusCode == http.StatusNotFound:
		info.Error = "上游还没有发布记录"
		return info
	case resp.StatusCode == http.StatusForbidden || resp.StatusCode == http.StatusTooManyRequests:
		info.Error = "更新服务暂时拒绝请求（触发频率限制），稍后再试"
		return info
	case resp.StatusCode != http.StatusOK:
		info.Error = fmt.Sprintf("更新服务返回 HTTP %d", resp.StatusCode)
		return info
	}

	var rel releasePayload
	if err := json.NewDecoder(io.LimitReader(resp.Body, 2<<20)).Decode(&rel); err != nil {
		info.Error = "更新信息解析失败"
		return info
	}
	// latest 正常不会给出 draft/prerelease，这是兜底：宁可漏提醒，不可把 beta 推给所有人
	if rel.Draft || rel.Prerelease {
		info.Error = "最新版本仍处于预发布状态"
		return info
	}

	latest := strings.TrimSpace(strings.TrimPrefix(rel.TagName, "v"))
	info.Latest = latest
	info.Name = rel.Name
	info.PageURL = rel.HTMLURL
	info.PublishedAt = rel.PublishedAt
	info.Notes = truncateNotes(rel.Body)
	for _, a := range rel.Assets {
		info.Assets = append(info.Assets, UpdateAsset{Name: a.Name, URL: a.BrowserDownloadURL, Size: a.Size})
	}

	if !isNewerVersion(latest, c.Current) {
		return info
	}
	info.HasUpdate = true
	return info
}

func truncateNotes(s string) string {
	s = strings.TrimSpace(s)
	if len(s) <= updateNotesLimit {
		return s
	}
	// 按字节截断可能切坏汉字，这里回退到最近的换行，再退到 rune 边界
	cut := s[:updateNotesLimit]
	if i := strings.LastIndexByte(cut, '\n'); i > updateNotesLimit/2 {
		return cut[:i] + "\n…"
	}
	for len(cut) > 0 && !utf8Start(cut[len(cut)-1]) {
		// 简单稳妥：退回合法 rune 起点
		if r := []rune(cut); len(r) > 0 {
			return string(r[:len(r)-1]) + "…"
		}
		break
	}
	return cut + "…"
}

// utf8Start 判断字节是否是 UTF-8 序列的起始字节（非 10xxxxxx）。
func utf8Start(b byte) bool { return b&0xC0 != 0x80 }

// --- 版本比较 ---

// parseVersion 解析点分数字版本，允许 v 前缀与 -pre/+build 后缀。
func parseVersion(s string) ([3]int, bool) {
	var out [3]int
	s = strings.TrimSpace(s)
	s = strings.TrimPrefix(strings.TrimPrefix(s, "v"), "V")
	if s == "" {
		return out, false
	}
	// 去掉 -beta.1 / +build 这类后缀：只比较主版本
	if i := strings.IndexAny(s, "-+"); i >= 0 {
		s = s[:i]
	}
	parts := strings.Split(s, ".")
	if len(parts) == 0 || len(parts) > 3 {
		return out, false
	}
	for i, p := range parts {
		n, err := strconv.Atoi(strings.TrimSpace(p))
		if err != nil || n < 0 {
			return out, false
		}
		out[i] = n
	}
	return out, true
}

// isNewerVersion 判断 candidate 是否比 current 新。无法解析时返回 false（不提醒）。
func isNewerVersion(candidate, current string) bool {
	cv, ok1 := parseVersion(candidate)
	cur, ok2 := parseVersion(current)
	if !ok1 || !ok2 {
		return false
	}
	return CompareVersions(cv, cur) > 0
}

// CompareVersions 比较两个已解析版本：a>b 返回 1，相等 0，a<b 返回 -1。
func CompareVersions(a, b [3]int) int {
	for i := 0; i < 3; i++ {
		switch {
		case a[i] > b[i]:
			return 1
		case a[i] < b[i]:
			return -1
		}
	}
	return 0
}

// IsNewer 供测试与外部调用：字符串版本比较。
func IsNewer(candidate, current string) bool { return isNewerVersion(candidate, current) }

// --- 资产选择与下载 ---

// PickAsset 按当前平台挑一个安装包。
//
// 命名约定来自 scripts/package-*.sh：
//
//	macOS   LocalPass-<ver>-universal.dmg
//	Windows LocalPass-<ver>-windows-amd64-setup.exe
//	Linux   localpass_<ver>_amd64.deb
func PickAsset(assets []UpdateAsset, goos string) (UpdateAsset, bool) {
	var want []string
	switch goos {
	case "darwin":
		want = []string{".dmg"}
	case "windows":
		want = []string{".exe"}
	case "linux":
		want = []string{".deb"}
	default:
		return UpdateAsset{}, false
	}
	// 先按后缀精确匹配，再退到包含匹配（大小写不敏感）
	for _, suffix := range want {
		for _, a := range assets {
			if strings.HasSuffix(strings.ToLower(a.Name), suffix) && a.URL != "" {
				return a, true
			}
		}
	}
	return UpdateAsset{}, false
}

// Download 把安装包下到 dir，并用同 Release 的 SHA256SUMS 校验。
//
// 不自动安装也不自动替换应用本体：macOS 的自替换在没有签名与稳定 bundle 路径时
// 极易把应用弄坏，Windows NSIS/Linux deb 也都需要用户确认或管理员密码。
// 这里只负责「把正确的包拿下来」，再由界面引导用户打开。
func (c *UpdateChecker) Download(info UpdateInfo, dir string) (UpdateDownload, error) {
	return c.downloadFor(info, dir, runtime.GOOS)
}

// downloadFor 让平台成为参数：测试不必依赖跑在哪个系统上。
func (c *UpdateChecker) downloadFor(info UpdateInfo, dir, goos string) (UpdateDownload, error) {
	var zero UpdateDownload
	asset, ok := PickAsset(info.Assets, goos)
	if !ok {
		return zero, fmt.Errorf("该版本没有适用于当前平台（%s）的安装包", goos)
	}
	if info.Latest == "" {
		return zero, errors.New("缺少版本号")
	}
	if dir == "" {
		return zero, errors.New("未指定下载目录")
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return zero, fmt.Errorf("创建下载目录失败：%w", err)
	}

	sums, _ := c.fetchChecksums(info)
	expect := ""
	if sums != nil {
		expect = sums[asset.Name]
	}

	target := filepath.Join(dir, filepath.Base(asset.Name))
	tmp := target + ".part"

	size, got, err := c.fetchToFile(asset.URL, tmp)
	if err != nil {
		os.Remove(tmp)
		return zero, err
	}
	if expect != "" && !strings.EqualFold(expect, got) {
		os.Remove(tmp)
		return zero, errors.New("安装包校验失败（可能与发布记录不一致），已丢弃下载文件")
	}
	if err := os.Rename(tmp, target); err != nil {
		os.Remove(tmp)
		return zero, fmt.Errorf("保存安装包失败：%w", err)
	}

	return UpdateDownload{
		Version:   info.Latest,
		Path:      target,
		AssetName: asset.Name,
		Size:      size,
		Verified:  expect != "",
	}, nil
}

// fetchToFile 下载到文件，同时算 sha256（避免为了校验再读一遍大文件）。
func (c *UpdateChecker) fetchToFile(url, dest string) (int64, string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), updateDownloadTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return 0, "", fmt.Errorf("构造下载请求失败：%w", err)
	}
	req.Header.Set("User-Agent", "LocalPass/"+c.Current)

	// 注意别复用 c.Client：它带 12 秒总超时（给 JSON 查询用的），
	// 十几 MB 的安装包在慢网下必然被它掐断（实测：24 秒后 context deadline exceeded）。
	// 这里改用「无客户端超时 + 5 分钟 context」的组合，超时由 ctx 统一管。
	client := &http.Client{}
	if c.Client != nil {
		client.Transport = c.Client.Transport
	}
	resp, err := client.Do(req)
	if err != nil {
		return 0, "", fmt.Errorf("下载失败：%w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return 0, "", fmt.Errorf("下载失败：HTTP %d", resp.StatusCode)
	}

	f, err := os.Create(dest)
	if err != nil {
		return 0, "", fmt.Errorf("创建文件失败：%w", err)
	}
	var src io.Reader = io.LimitReader(resp.Body, updateMaxBytes)
	if c.OnProgress != nil {
		src = &progressReader{r: src, total: resp.ContentLength, on: c.OnProgress}
	}
	h := sha256.New()
	n, copyErr := io.Copy(io.MultiWriter(f, h), src)
	closeErr := f.Close()
	if copyErr != nil {
		if errors.Is(copyErr, context.DeadlineExceeded) || errors.Is(context.Cause(ctx), context.DeadlineExceeded) {
			return n, "", errors.New("下载超时，请检查网络后重试")
		}
		return n, "", fmt.Errorf("写入安装包失败：%w", copyErr)
	}
	if closeErr != nil {
		return n, "", fmt.Errorf("写入安装包失败：%w", closeErr)
	}
	if n == 0 {
		return 0, "", errors.New("下载到的文件为空")
	}
	return n, hex.EncodeToString(h.Sum(nil)), nil
}

// progressReader 按时间节流上报进度：每块都回调会把事件通道刷爆，
// 200ms 一次既够 UI 平滑，也不会让 IPC 成为下载瓶颈。
type progressReader struct {
	r        io.Reader
	on       func(received, total int64)
	total    int64
	received int64
	last     time.Time
}

func (p *progressReader) Read(b []byte) (int, error) {
	n, err := p.r.Read(b)
	p.received += int64(n)
	if p.on != nil {
		now := time.Now()
		if now.Sub(p.last) >= 200*time.Millisecond || err != nil {
			p.last = now
			p.on(p.received, p.total)
		}
	}
	return n, err
}

// fetchChecksums 取同 Release 的 SHA256SUMS，返回 文件名→摘要。
// 取不到就不校验（Verified=false），不因此阻断下载：老版本 Release 里可能没有这个文件。
func (c *UpdateChecker) fetchChecksums(info UpdateInfo) (map[string]string, error) {
	var url string
	for _, a := range info.Assets {
		if strings.EqualFold(a.Name, "SHA256SUMS") {
			url = a.URL
			break
		}
	}
	if url == "" {
		return nil, errors.New("该版本没有校验和文件")
	}

	ctx, cancel := context.WithTimeout(context.Background(), updateTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "LocalPass/"+c.Current)
	client := c.Client
	if client == nil {
		client = &http.Client{Timeout: updateTimeout}
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("校验和下载失败：HTTP %d", resp.StatusCode)
	}

	sums := make(map[string]string, 8)
	sc := bufio.NewScanner(io.LimitReader(resp.Body, 1<<20))
	for sc.Scan() {
		fields := strings.Fields(sc.Text())
		if len(fields) != 2 {
			continue
		}
		name := strings.TrimPrefix(fields[1], "*")
		sums[name] = strings.ToLower(fields[0])
	}
	if err := sc.Err(); err != nil {
		return nil, err
	}
	if len(sums) == 0 {
		return nil, errors.New("校验和文件为空")
	}
	return sums, nil
}
