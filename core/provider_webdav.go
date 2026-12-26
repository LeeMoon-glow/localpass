package core

import (
	"bytes"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"path"
	"strconv"
	"strings"
	"time"
)

// 云端密码库文件名。坚果云等 WebDAV 服务上就是「服务器地址 + data.vault」。
const webdavVaultFile = "data.vault"

// 服务商不允许直接写根目录时使用的子目录名（坚果云的 /dav/ 就是这种情况）。
const webdavContainerFolder = "LocalPass"

// readOnlyRootHosts 记录「WebDAV 根目录可读不可写」的服务商域名。
// 坚果云实测：对 /dav/ 发 PROPFIND 返回 207，PUT 却返回 404；写进 /dav/任意子目录则 201。
// 变量形式便于测试注入本地假服务器。
var readOnlyRootHosts = []string{"dav.jianguoyun.com"}

func isReadOnlyRootHost(hostname string) bool {
	for _, h := range readOnlyRootHosts {
		if strings.EqualFold(h, hostname) {
			return true
		}
	}
	return false
}

var (
	// ErrRemoteFileNotFound 云端还没有密码库文件：首次使用，不是配置失效。
	// UI 靠它区分「还没上传」与「连不上/认证失败」。
	ErrRemoteFileNotFound = errors.New("云端文件不存在")
	// ErrRemoteAuth 凭据被拒。坚果云必须用「应用密码」，用登录密码会一直 401。
	ErrRemoteAuth = errors.New("云端认证失败")
)

type ProviderWebDAV struct {
	endpoint string
	username string
	password string
	client   *http.Client
	verified bool // 认证通过后置位，避免每次刷新状态都多打一次请求
}

// NormalizeWebDAVConfig 就地规范化待落盘的 WebDAV 配置。
// 除补全协议与路径外，还会把 URL 内嵌的 user:pass@ 提取到独立字段并彻底剥离：
// endpoint 会明文写进 config.json 并出现在诊断报告里，绝不能残留密码。
func NormalizeWebDAVConfig(settings map[string]string) error {
	endpoint := strings.TrimSpace(settings["endpoint"])
	user := strings.TrimSpace(settings["username"])
	pass := strings.TrimSpace(settings["password"])

	if endpoint == "" {
		return errors.New("WebDAV 配置不完整：地址、用户名、密码都要填写")
	}

	if !strings.Contains(endpoint, "://") {
		endpoint = "https://" + endpoint
	}
	u, err := url.Parse(endpoint)
	if err != nil || u.Host == "" {
		// 错误信息不回显原始地址：它可能内嵌 user:pass@，会写进日志与界面。
		return errors.New("WebDAV 地址无效：请检查地址是否包含合法主机")
	}

	if u.User != nil {
		if user == "" {
			user = u.User.Username()
		}
		if pass == "" {
			if p, ok := u.User.Password(); ok {
				pass = p
			}
		}
		u.User = nil
	}
	if user == "" || pass == "" {
		return errors.New("WebDAV 配置不完整：地址、用户名、密码都要填写")
	}

	// 坚果云的 WebDAV 根在 /dav/：只填了域名时自动补全，否则请求会落到网站根目录
	if strings.EqualFold(u.Host, "dav.jianguoyun.com") && (u.Path == "" || u.Path == "/") {
		u.Path = "/dav/"
	}

	// 路径规范化：合并重复斜杠、去掉误填进地址里的文件名。
	// 这些手误都会让 PUT 落到不存在的路径上，表现为「上传失败（HTTP 404）」。
	cleanPath := path.Clean("/" + u.Path)
	if strings.HasSuffix(strings.ToLower(cleanPath), "/"+webdavVaultFile) {
		cleanPath = path.Dir(cleanPath)
	}
	if !strings.HasSuffix(cleanPath, "/") {
		cleanPath += "/"
	}
	// 坚果云的 /dav/ 根目录「可读不可写」：PROPFIND 返回 207，但 PUT 直接 404
	// （实测：同一账号在 /dav/LocalPass/ 下 PUT 成功）。Zotero 等第三方应用也是
	// 自动建自己的子目录。只在用户填的就是根目录时补一层，填了子目录完全尊重用户。
	if isReadOnlyRootHost(u.Hostname()) && path.Clean(cleanPath) == "/dav" {
		cleanPath = "/dav/" + webdavContainerFolder + "/"
	}

	u.Path = cleanPath
	u.RawPath = ""
	u.RawQuery = ""
	u.Fragment = ""

	settings["endpoint"] = u.String()
	settings["username"] = user
	settings["password"] = pass
	return nil
}

// Authorize 校验并规范化配置。地址缺协议头会自动补 https://，末尾补 /。
func (p *ProviderWebDAV) Authorize(syncConfig map[string]string) error {
	clean := make(map[string]string, len(syncConfig))
	for k, v := range syncConfig {
		clean[k] = v
	}
	if err := NormalizeWebDAVConfig(clean); err != nil {
		return err
	}

	p.endpoint = clean["endpoint"]
	p.username = clean["username"]
	p.password = clean["password"]
	p.client = &http.Client{Timeout: 30 * time.Second}
	p.verified = false
	return nil
}

// Endpoint 返回规范化后的地址（可能已被补上容器子目录）。
func (p *ProviderWebDAV) Endpoint() string { return p.endpoint }

func (p *ProviderWebDAV) fileURL() string { return p.endpoint + webdavVaultFile }

// missingObject 判断状态码是否表示「目标还不存在」。
//
// 坚果云对「父目录不存在」的文件请求返回 409 Conflict（不是 404）：
//
//	HEAD /dav/LocalPass/data.vault → 409 ObjectNotFound 类型的错误
//
// 只认 404 的话，首次同步会被当成硬失败直接回滚，连建目录的机会都没有。
func missingObject(status int) bool {
	return status == http.StatusNotFound || status == http.StatusConflict
}

func (p *ProviderWebDAV) do(method, target string, body io.Reader) (*http.Response, error) {
	req, err := http.NewRequest(method, target, body)
	if err != nil {
		return nil, err
	}
	req.SetBasicAuth(p.username, p.password)
	if method == http.MethodPut {
		req.Header.Set("Content-Type", "application/octet-stream")
	}
	return p.client.Do(req)
}

// authError 只把 401 判为凭据问题。
//
// 403 不能算认证失败：实测坚果云对「用错的密码」返回 401，而 403 全部来自
// 路径/权限/限流（例如对已存在的根目录发 MKCOL）。以前把 403 归为 ErrRemoteAuth，
// 导致「目录建不出来」被报成「云端认证失败」，把排查方向带偏。
func authError(status int) error {
	if status == http.StatusUnauthorized {
		return fmt.Errorf("%w（HTTP 401）：请使用坚果云的「应用密码」，登录密码会被拒绝", ErrRemoteAuth)
	}
	return nil
}

// forbiddenError 解释 403：服务端认得你，但拒绝这次操作。
func forbiddenError(op, target, detail string) error {
	msg := fmt.Sprintf("%s被拒绝（HTTP 403）：%s —— 可能原因：该路径不允许写入、坚果云请求过于频繁被限流（等 1~2 分钟再试），或应用密码已失去该目录权限", op, target)
	if detail != "" {
		msg += "；服务端说明：" + detail
	}
	return errors.New(msg)
}

// readSnippet 读出响应体的前 256 字节并压成一行 —— 服务端拒绝时往往在里面
// 写了原因（限流、目录不存在等），丢掉这些信息就只能靠猜。
func readSnippet(r io.Reader) string {
	buf, _ := io.ReadAll(io.LimitReader(r, 256))
	return strings.Join(strings.Fields(string(buf)), " ")
}

// UploadVault 上传密文。目标目录不存在时先逐级 MKCOL 再重试 ——
// WebDAV 不会自动创建父目录，这也是「上传失败（HTTP 404）」最常见的原因
// （用户在服务器地址后面填了 /LocalPass/ 之类的子目录，而该目录还没建）。
func (p *ProviderWebDAV) UploadVault(vaultData []byte) error {
	code, err := p.put(vaultData)
	if err == nil {
		return nil
	}
	// 404/409 是标准的「目录不存在」；403 也一并看一眼 —— 部分服务端对
	// 「往不存在的目录 PUT」返回 403 而不是 404。
	if code == http.StatusNotFound || code == http.StatusConflict || code == http.StatusForbidden {
		// 先确认目标目录到底在不在：目录存在时（限流、只读、权限不足）不要再发
		// 一串 MKCOL，否则被限流时越试越糟。真实原因直接由 PUT 的错误带上去。
		if exists, _ := p.collectionExists(p.endpoint); exists {
			return err
		}
		if cerr := p.ensureCollection(); cerr != nil {
			if errors.Is(cerr, ErrRemoteAuth) {
				return cerr
			}
			return err
		}
		if _, rerr := p.put(vaultData); rerr != nil {
			return rerr
		}
		return nil
	}
	return err
}

func (p *ProviderWebDAV) put(vaultData []byte) (int, error) {
	resp, err := p.do(http.MethodPut, p.fileURL(), bytes.NewReader(vaultData))
	if err != nil {
		return 0, fmt.Errorf("上传失败：%w", err)
	}
	defer resp.Body.Close()
	detail := readSnippet(resp.Body)

	if err := authError(resp.StatusCode); err != nil {
		return resp.StatusCode, err
	}
	if resp.StatusCode >= 200 && resp.StatusCode < 300 {
		return resp.StatusCode, nil
	}
	if resp.StatusCode == http.StatusForbidden {
		return resp.StatusCode, forbiddenError("上传", p.fileURL(), detail)
	}
	return resp.StatusCode, statusError("上传", resp.StatusCode, p.fileURL())
}

// ensureCollection 逐级确保 endpoint 指向的目录存在。
//
// 关键点：不能盲目 MKCOL。服务商的 WebDAV 根（坚果云的 /dav/、Nextcloud 的
// /remote.php/dav/files/<user>/）是预置的，对它发 MKCOL 会被拒绝 —— 坚果云返回
// 403 而不是规范里的 405，于是「建目录」这一步直接失败，还被误报成认证失败。
// 所以先 PROPFIND 判断存在性，只对确实缺失的层级建目录；MKCOL 遇 403 也只跳过，
// 让后续 PUT 暴露真实原因。
func (p *ProviderWebDAV) ensureCollection() error {
	u, err := url.Parse(p.endpoint)
	if err != nil {
		return fmt.Errorf("服务器地址无效：%w", err)
	}

	cur := u.Scheme + "://" + u.Host + "/"
	for _, seg := range strings.Split(strings.Trim(u.Path, "/"), "/") {
		if seg == "" {
			continue
		}
		cur += url.PathEscape(seg) + "/"

		exists, err := p.collectionExists(cur)
		if err != nil {
			return err
		}
		if exists {
			continue
		}

		resp, err := p.do("MKCOL", cur, nil)
		if err != nil {
			return fmt.Errorf("创建云端目录失败：%w", err)
		}
		io.Copy(io.Discard, resp.Body)
		resp.Body.Close()

		if err := authError(resp.StatusCode); err != nil {
			return err
		}
		switch resp.StatusCode {
		case http.StatusOK, http.StatusCreated, http.StatusNoContent,
			http.StatusMovedPermanently, http.StatusFound,
			http.StatusMethodNotAllowed: // 已存在（规范做法）
			// 正常
		case http.StatusForbidden:
			// 预置目录不允许重建、或该层被限流：跳过，交给 PUT 判定
			continue
		case http.StatusConflict:
			return fmt.Errorf("云端目录 %s 无法创建（HTTP 409）：上级目录不存在或无写入权限", cur)
		default:
			if resp.StatusCode >= 400 {
				return fmt.Errorf("云端目录 %s 不可用（HTTP %d）", cur, resp.StatusCode)
			}
		}
	}
	return nil
}

// collectionExists 用 Depth:0 的 PROPFIND 判断目录是否已存在。
// 除 404 外一律按「存在」处理，宁可少建一次也不误判。
func (p *ProviderWebDAV) collectionExists(target string) (bool, error) {
	resp, err := p.do("PROPFIND", target, strings.NewReader(
		`<?xml version="1.0" encoding="utf-8"?><D:propfind xmlns:D="DAV:"><D:prop><D:resourcetype/></D:prop></D:propfind>`))
	if err != nil {
		return false, fmt.Errorf("检查云端目录失败：%w", err)
	}
	defer resp.Body.Close()
	io.Copy(io.Discard, resp.Body)

	if err := authError(resp.StatusCode); err != nil {
		return false, err
	}
	if missingObject(resp.StatusCode) {
		return false, nil
	}
	return true, nil
}

// statusError 把常见 WebDAV 状态码翻成可执行的提示。
func statusError(op string, code int, target string) error {
	switch code {
	case http.StatusNotFound:
		return fmt.Errorf("%s失败（HTTP 404）：无法写入 %s —— 云端路径不存在或不可写。坚果云的 /dav/ 根目录可读不可写，应使用带子目录的地址（如 https://dav.jianguoyun.com/dav/LocalPass/，子目录会自动创建）", op, target)
	case http.StatusConflict:
		return fmt.Errorf("%s失败（HTTP 409）：父目录不存在或路径冲突。坚果云要求上级目录先存在，程序会自动创建缺失的那一层", op)
	case http.StatusInsufficientStorage:
		return fmt.Errorf("%s失败（HTTP 507）：云端空间不足", op)
	case http.StatusRequestEntityTooLarge:
		return fmt.Errorf("%s失败（HTTP 413）：云端拒绝过大的文件", op)
	default:
		return fmt.Errorf("%s失败（HTTP %d）", op, code)
	}
}

func (p *ProviderWebDAV) DownloadVault() ([]byte, error) {
	resp, err := p.do(http.MethodGet, p.fileURL(), nil)
	if err != nil {
		return nil, fmt.Errorf("下载失败：%w", err)
	}
	defer resp.Body.Close()

	if err := authError(resp.StatusCode); err != nil {
		return nil, err
	}
	if missingObject(resp.StatusCode) {
		return nil, fmt.Errorf("%w: %s", ErrRemoteFileNotFound, webdavVaultFile)
	}
	if resp.StatusCode == http.StatusForbidden {
		return nil, forbiddenError("下载", p.fileURL(), readSnippet(resp.Body))
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, statusError("下载", resp.StatusCode, p.fileURL())
	}

	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, fmt.Errorf("读取云端数据失败：%w", err)
	}
	if len(body) == 0 {
		return nil, fmt.Errorf("%w: 云端文件为空", ErrRemoteFileNotFound)
	}
	return body, nil
}

// GetFileInfo 优先 HEAD；服务器不支持 HEAD（405/501）或没给 Content-Length 时回退 PROPFIND。
// 很多 WebDAV 实现（包括部分网盘）对 HEAD 返回 405，只认 PROPFIND。
func (p *ProviderWebDAV) GetFileInfo() (*RemoteFileInfo, error) {
	info, headErr := p.headInfo()
	if headErr == nil {
		return info, nil
	}
	if errors.Is(headErr, ErrRemoteFileNotFound) || errors.Is(headErr, ErrRemoteAuth) {
		return nil, headErr
	}

	if info, err := p.propfindInfo(); err == nil {
		return info, nil
	}
	return nil, headErr
}

func (p *ProviderWebDAV) headInfo() (*RemoteFileInfo, error) {
	resp, err := p.do(http.MethodHead, p.fileURL(), nil)
	if err != nil {
		return nil, fmt.Errorf("无法连接云端：%w", err)
	}
	defer resp.Body.Close()

	if err := authError(resp.StatusCode); err != nil {
		return nil, err
	}
	if missingObject(resp.StatusCode) {
		return nil, fmt.Errorf("%w: %s", ErrRemoteFileNotFound, webdavVaultFile)
	}
	if resp.StatusCode == http.StatusMethodNotAllowed || resp.StatusCode == http.StatusNotImplemented {
		return nil, fmt.Errorf("服务器不支持 HEAD（HTTP %d）", resp.StatusCode)
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, fmt.Errorf("读取云端信息失败（HTTP %d）", resp.StatusCode)
	}
	if resp.ContentLength <= 0 {
		return nil, fmt.Errorf("服务器未返回 Content-Length")
	}

	info := &RemoteFileInfo{Size: resp.ContentLength, WebURL: p.fileURL()}
	if lm := resp.Header.Get("Last-Modified"); lm != "" {
		if t, err := http.ParseTime(lm); err == nil {
			info.LastModified = t.Format(time.RFC3339)
		}
	}
	return info, nil
}

type davMultiStatus struct {
	Responses []struct {
		Propstats []struct {
			Prop struct {
				ContentLength string `xml:"getcontentlength"`
				LastModified  string `xml:"getlastmodified"`
			} `xml:"prop"`
		} `xml:"propstat"`
	} `xml:"response"`
}

func (p *ProviderWebDAV) propfindInfo() (*RemoteFileInfo, error) {
	resp, err := p.do("PROPFIND", p.fileURL(), strings.NewReader(
		`<?xml version="1.0" encoding="utf-8"?><D:propfind xmlns:D="DAV:"><D:prop>`+
			`<D:getcontentlength/><D:getlastmodified/></D:prop></D:propfind>`))
	if err != nil {
		return nil, fmt.Errorf("PROPFIND 失败：%w", err)
	}
	defer resp.Body.Close()

	if err := authError(resp.StatusCode); err != nil {
		return nil, err
	}
	if missingObject(resp.StatusCode) {
		return nil, fmt.Errorf("%w: %s", ErrRemoteFileNotFound, webdavVaultFile)
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, fmt.Errorf("PROPFIND 失败（HTTP %d）", resp.StatusCode)
	}

	var ms davMultiStatus
	if err := xml.NewDecoder(resp.Body).Decode(&ms); err != nil {
		return nil, fmt.Errorf("解析 PROPFIND 响应失败：%w", err)
	}

	for _, r := range ms.Responses {
		for _, ps := range r.Propstats {
			if ps.Prop.ContentLength == "" && ps.Prop.LastModified == "" {
				continue
			}
			info := &RemoteFileInfo{WebURL: p.fileURL()}
			if n, err := strconv.ParseInt(strings.TrimSpace(ps.Prop.ContentLength), 10, 64); err == nil {
				info.Size = n
			}
			if t, err := http.ParseTime(strings.TrimSpace(ps.Prop.LastModified)); err == nil {
				info.LastModified = t.Format(time.RFC3339)
			}
			return info, nil
		}
	}
	return nil, fmt.Errorf("PROPFIND 未返回文件属性")
}

func (p *ProviderWebDAV) GetLastModified() (time.Time, error) {
	info, err := p.GetFileInfo()
	if err != nil {
		return time.Time{}, err
	}
	if info.LastModified == "" {
		return time.Time{}, fmt.Errorf("云端未提供最后修改时间")
	}
	return time.Parse(time.RFC3339, info.LastModified)
}

// GetUserInfo 会真的向云端发一次请求验证凭据 —— 否则界面上永远显示「已连接」，
// 配置错了也看不出来（这正是「保存后一片绿、同步却没反应」的来源之一）。
func (p *ProviderWebDAV) GetUserInfo() (string, error) {
	if p.verified {
		return p.username, nil
	}
	resp, err := p.do("PROPFIND", p.endpoint, strings.NewReader(
		`<?xml version="1.0" encoding="utf-8"?><D:propfind xmlns:D="DAV:"><D:prop><D:resourcetype/></D:prop></D:propfind>`))
	if err != nil {
		return "", fmt.Errorf("无法连接云端：%w", err)
	}
	defer resp.Body.Close()
	detail := readSnippet(resp.Body)

	if err := authError(resp.StatusCode); err != nil {
		return "", err
	}
	if missingObject(resp.StatusCode) {
		// 目录还没建：凭据本身可能是对的，交给上传流程 MKCOL 再判定，
		// 不能因为「地址里的子目录不存在」就把整份配置判死。
		return "", fmt.Errorf("%w: 目录 %s 尚不存在", ErrRemoteFileNotFound, p.endpoint)
	}
	if resp.StatusCode == http.StatusForbidden {
		return "", forbiddenError("访问", p.endpoint, detail)
	}
	if resp.StatusCode >= 400 {
		return "", fmt.Errorf("云端返回 HTTP %d", resp.StatusCode)
	}
	p.verified = true
	return p.username, nil
}

// ProbeStep 是「诊断连接」里的一步：做了哪个请求、服务端怎么答、意味着什么。
type ProbeStep struct {
	Method string `json:"method"`
	URL    string `json:"url"`
	Status int    `json:"status"`
	Detail string `json:"detail"`
}

// Probe 按同步实际用到的请求顺序探一遍，用于把「连接失败」拆成可定位的步骤。
// 只发只读请求（PROPFIND/HEAD/OPTIONS），不会改动云端任何内容。
func (p *ProviderWebDAV) Probe() []ProbeStep {
	steps := []ProbeStep{
		{Method: "OPTIONS", URL: p.endpoint},
		{Method: "PROPFIND", URL: p.endpoint},
		{Method: "HEAD", URL: p.fileURL()},
	}

	out := make([]ProbeStep, 0, len(steps))
	for _, st := range steps {
		step := st
		var body io.Reader
		if step.Method == "PROPFIND" {
			body = strings.NewReader(
				`<?xml version="1.0" encoding="utf-8"?><D:propfind xmlns:D="DAV:"><D:prop><D:resourcetype/></D:prop></D:propfind>`)
		}
		resp, err := p.do(step.Method, step.URL, body)
		if err != nil {
			step.Detail = "请求未发出：" + err.Error()
			out = append(out, step)
			continue
		}
		step.Status = resp.StatusCode
		step.Detail = readSnippet(resp.Body)
		resp.Body.Close()
		out = append(out, step)
	}
	return out
}
