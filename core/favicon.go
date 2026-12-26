package core

import (
	"bytes"
	"context"
	"crypto/sha1"
	"encoding/base64"
	"encoding/binary"
	"encoding/hex"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"io"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

// ---------------------------------------------------------------------------
// 站点图标（favicon）
//
// 设计约束：
//  1. 只直连目标站点，不经过 Google / DuckDuckGo 之类的第三方图标服务——
//     密码库里的域名本身就是敏感信息，不该交给第三方拼凑画像。
//  2. 结果落盘缓存，离线也能显示；失败也记一笔，避免每次启动重复打扰站点。
//  3. 单次取图有超时与体积上限，多个站点并发取图有限流，不阻塞 UI。
// ---------------------------------------------------------------------------

const (
	faviconFileTTL   = 30 * 24 * time.Hour // 成功结果缓存 30 天
	faviconFailTTL   = 24 * time.Hour      // 失败结果缓存 1 天
	faviconMemTTL    = 6 * time.Hour
	faviconMaxBytes  = 512 << 10        // 单张图标上限 512KB
	faviconHTMLBytes = 256 << 10        // 首页 HTML 只读前 256KB
	faviconWorkers   = 6                // 并发取图上限
	faviconBudget    = 10 * time.Second // 单个站点的总预算，超时即放弃
	faviconUserAgent = "Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) " +
		"AppleWebKit/605.1.15 (KHTML, like Gecko) Version/17.0 Safari/605.1.15 LocalPass/1.0"
)

// FaviconStore 负责「网址 → 图标 data URI」的获取与缓存，方法可并发调用。
type FaviconStore struct {
	dir    string
	client *http.Client
	sem    chan struct{}

	mu  sync.Mutex
	mem map[string]faviconEntry
}

type faviconEntry struct {
	uri string
	at  time.Time
}

// NewFaviconStore 创建图标缓存，dir 一般取 ~/.localpass/favicons。
func NewFaviconStore(dir string) *FaviconStore {
	_ = os.MkdirAll(dir, 0o700)
	return &FaviconStore{
		dir: dir,
		client: &http.Client{
			Timeout: 6 * time.Second,
			Transport: &http.Transport{
				// 每一跳（含重定向）都在拨号前解析并校验目标 IP，防止 DNS rebinding 与内网 SSRF。
				DialContext: faviconSafeDial,
			},
			CheckRedirect: func(req *http.Request, via []*http.Request) error {
				if len(via) >= 4 {
					return http.ErrUseLastResponse
				}
				return nil
			},
		},
		sem: make(chan struct{}, faviconWorkers),
		mem: make(map[string]faviconEntry),
	}
}

// Get 返回可直接放进 <img src> 的 data URI；取不到则返回空串（由前端回退首字母）。
// 该方法是阻塞的，调用方应在独立 goroutine 中执行（Wails 绑定即如此）。
func (s *FaviconStore) Get(rawURL string) string {
	host, base, ok := parseSiteURL(rawURL)
	if !ok {
		return ""
	}

	if uri, hit := s.fromMem(host); hit {
		return uri
	}

	// 限流：拿不到槽位就直接放弃，宁可显示首字母也不卡住界面
	select {
	case s.sem <- struct{}{}:
		defer func() { <-s.sem }()
	case <-time.After(3 * time.Second):
		return ""
	}

	if uri, ok := s.fromDisk(host); ok {
		s.put(host, uri)
		return uri
	}

	// 整站预算：无论多少个候选地址，超时就收手，避免一个无响应的站点拖住并发槽
	ctx, cancel := context.WithTimeout(context.Background(), faviconBudget)
	defer cancel()

	uri := s.fetch(ctx, base)
	s.put(host, uri)
	s.toDisk(host, uri)
	return uri
}

// Clear 清空磁盘与内存缓存（设置页「重新获取图标」用）。
func (s *FaviconStore) Clear() {
	s.mu.Lock()
	s.mem = make(map[string]faviconEntry)
	s.mu.Unlock()

	entries, err := os.ReadDir(s.dir)
	if err != nil {
		return
	}
	for _, e := range entries {
		if !e.IsDir() {
			_ = os.Remove(filepath.Join(s.dir, e.Name()))
		}
	}
}

/* ------------------------------ 缓存读写 ------------------------------ */

func (s *FaviconStore) fromMem(host string) (string, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	e, ok := s.mem[host]
	if !ok || time.Since(e.at) > faviconMemTTL {
		return "", false
	}
	return e.uri, true
}

func (s *FaviconStore) put(host, uri string) {
	s.mu.Lock()
	s.mem[host] = faviconEntry{uri: uri, at: time.Now()}
	s.mu.Unlock()
}

func (s *FaviconStore) cachePath(host string) string {
	sum := sha1.Sum([]byte(host))
	return filepath.Join(s.dir, hex.EncodeToString(sum[:10])+".txt")
}

func (s *FaviconStore) fromDisk(host string) (string, bool) {
	path := s.cachePath(host)
	st, err := os.Stat(path)
	if err != nil {
		return "", false
	}
	ttl := faviconFileTTL
	if st.Size() == 0 {
		ttl = faviconFailTTL
	}
	if time.Since(st.ModTime()) > ttl {
		return "", false
	}
	b, err := os.ReadFile(path)
	if err != nil {
		return "", false
	}
	return string(b), true
}

func (s *FaviconStore) toDisk(host, uri string) {
	_ = os.WriteFile(s.cachePath(host), []byte(uri), 0o600)
}

/* ------------------------------ 取图流程 ------------------------------ */

func (s *FaviconStore) fetch(ctx context.Context, base *url.URL) string {
	// 1. 首页里声明的图标（尺寸最大的那个）
	if href, ok := s.discover(ctx, base); ok {
		if uri := s.tryIcon(ctx, href); uri != "" {
			return uri
		}
	}

	// 2. 约定俗成的固定路径，由大到小
	for _, p := range []string{"/apple-touch-icon.png", "/apple-touch-icon-precomposed.png", "/favicon.ico"} {
		if ctx.Err() != nil {
			return ""
		}
		u := base.ResolveReference(&url.URL{Path: p})
		if uri := s.tryIcon(ctx, u.String()); uri != "" {
			return uri
		}
	}
	return ""
}

// discover 抓首页 HTML，挑 rel 含 icon 的 link 里尺寸最大的。
func (s *FaviconStore) discover(ctx context.Context, base *url.URL) (string, bool) {
	body, ok := s.get(ctx, base.String(), "text/html,application/xhtml+xml")
	if !ok {
		return "", false
	}
	head := body
	if len(head) > faviconHTMLBytes {
		head = head[:faviconHTMLBytes]
	}

	type cand struct {
		href  string
		score int
	}
	var cands []cand

	for _, tag := range linkTagRe.FindAll(head, -1) {
		attrs := parseAttrs(tag)
		rel := strings.ToLower(attrs["rel"])
		if !strings.Contains(rel, "icon") || strings.Contains(rel, "mask") {
			continue
		}
		href := strings.TrimSpace(attrs["href"])
		if href == "" || strings.HasPrefix(strings.ToLower(href), "data:") {
			continue
		}
		abs, err := base.Parse(href)
		if err != nil || (abs.Scheme != "http" && abs.Scheme != "https") {
			continue
		}
		// 只取同站（或父子域）图标，避免把用户的域名泄露给第三方主机
		if !sameSiteHost(base.Hostname(), abs.Hostname()) {
			continue
		}

		score := 0
		switch strings.ToLower(strings.TrimSpace(attrs["sizes"])) {
		case "any":
			score = 220 // 通常是 SVG，矢量最清晰
		case "":
			score = 32
		default:
			// 形如 "32x32 16x16"
			for _, part := range strings.Fields(strings.ToLower(attrs["sizes"])) {
				if w, _, found := strings.Cut(part, "x"); found {
					if n, err := strconv.Atoi(w); err == nil && n > score {
						score = n
					}
				}
			}
			if score == 0 {
				score = 32
			}
		}
		if strings.Contains(rel, "apple-touch-icon") {
			score += 12 // 常见 180×180，比同尺寸 ico 更好看
		}
		cands = append(cands, cand{href: abs.String(), score: score})
	}

	if len(cands) == 0 {
		return "", false
	}
	sort.SliceStable(cands, func(i, j int) bool { return cands[i].score > cands[j].score })
	return cands[0].href, true
}

// tryIcon 下载单个候选地址并归一化成 data URI。
func (s *FaviconStore) tryIcon(ctx context.Context, rawURL string) string {
	body, ok := s.get(ctx, rawURL, "image/*,*/*;q=0.8")
	if !ok {
		return ""
	}
	return normalizeIcon(body)
}

func (s *FaviconStore) get(ctx context.Context, rawURL, accept string) ([]byte, bool) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return nil, false
	}
	req.Header.Set("User-Agent", faviconUserAgent)
	req.Header.Set("Accept", accept)

	resp, err := s.client.Do(req)
	if err != nil {
		return nil, false
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, false
	}

	limit := int64(faviconHTMLBytes)
	if strings.Contains(accept, "image") {
		limit = faviconMaxBytes
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, limit))
	if err != nil || len(body) == 0 {
		return nil, false
	}
	return body, true
}

/* ------------------------------ 格式归一化 ------------------------------ */

// normalizeIcon 判断真实格式并转 data URI；ICO 会解出最大的一帧转成 PNG
// （WKWebView 对 image/x-icon 支持不稳定，转成 PNG 最稳）。
func normalizeIcon(b []byte) string {
	switch {
	case len(b) > 8 && bytes.Equal(b[:8], []byte{0x89, 'P', 'N', 'G', '\r', '\n', 0x1a, '\n'}):
		return dataURI("image/png", b)
	case len(b) > 3 && b[0] == 0xFF && b[1] == 0xD8:
		return dataURI("image/jpeg", b)
	case len(b) > 12 && bytes.Equal(b[:4], []byte("RIFF")) && bytes.Equal(b[8:12], []byte("WEBP")):
		return dataURI("image/webp", b)
	case len(b) > 6 && (bytes.Equal(b[:6], []byte("GIF87a")) || bytes.Equal(b[:6], []byte("GIF89a"))):
		return dataURI("image/gif", b)
	case looksLikeSVG(b):
		return dataURI("image/svg+xml", b)
	case len(b) > 6 && b[0] == 0 && b[1] == 0 && b[2] == 1 && b[3] == 0:
		if pngBytes, ok := icoToPNG(b); ok {
			return dataURI("image/png", pngBytes)
		}
	}
	return ""
}

func looksLikeSVG(b []byte) bool {
	head := b
	if len(head) > 512 {
		head = head[:512]
	}
	return bytes.Contains(bytes.ToLower(head), []byte("<svg"))
}

func dataURI(mime string, b []byte) string {
	return "data:" + mime + ";base64," + base64.StdEncoding.EncodeToString(b)
}

// icoToPNG 从 ICO 里挑面积最大的一帧，内嵌 PNG 直接返回，BMP 帧手工解码。
func icoToPNG(b []byte) ([]byte, bool) {
	count := int(binary.LittleEndian.Uint16(b[4:6]))
	if count <= 0 || count > 64 {
		return nil, false
	}

	type frame struct {
		w, h, size, off int
	}
	best := frame{}
	for i := 0; i < count; i++ {
		p := 6 + i*16
		if p+16 > len(b) {
			break
		}
		w := int(b[p])
		if w == 0 {
			w = 256
		}
		h := int(b[p+1])
		if h == 0 {
			h = 256
		}
		size := int(binary.LittleEndian.Uint32(b[p+8:]))
		off := int(binary.LittleEndian.Uint32(b[p+12:]))
		if size <= 0 || off <= 0 || off+size > len(b) {
			continue
		}
		if w*h > best.w*best.h {
			best = frame{w, h, size, off}
		}
	}
	if best.size == 0 {
		return nil, false
	}

	payload := b[best.off : best.off+best.size]
	if len(payload) > 8 && bytes.Equal(payload[:4], []byte{0x89, 'P', 'N', 'G'}) {
		return payload, true
	}
	return decodeICOBitmap(payload, best.w, best.h)
}

// decodeICOBitmap 处理最常见的 24/32 位 BI_RGB 图标帧。
func decodeICOBitmap(p []byte, w, h int) ([]byte, bool) {
	if len(p) < 40 {
		return nil, false
	}
	headerSize := int(binary.LittleEndian.Uint32(p[0:]))
	if headerSize != 40 {
		return nil, false // 只处理 BITMAPINFOHEADER
	}
	bw := int(int32(binary.LittleEndian.Uint32(p[4:])))
	bh := int(int32(binary.LittleEndian.Uint32(p[8:])))
	bpp := int(binary.LittleEndian.Uint16(p[14:]))
	compression := int(binary.LittleEndian.Uint32(p[16:]))
	if compression != 0 {
		return nil, false // 不支持压缩帧
	}
	// ICO 里的高度是「图像 + AND 掩码」的两倍
	if bh == 2*h || (h > 0 && bh == 2*h) {
		bh = h
	}
	if w <= 0 {
		w = bw
	}
	if bw <= 0 || bh <= 0 || bw > 512 || bh > 512 || w != bw {
		return nil, false
	}
	if bpp != 24 && bpp != 32 {
		return nil, false
	}

	rowSize := ((bw*bpp + 31) / 32) * 4
	if len(p) < 40+rowSize*bh {
		return nil, false
	}

	out := image.NewNRGBA(image.Rect(0, 0, bw, bh))
	for y := 0; y < bh; y++ {
		src := 40 + (bh-1-y)*rowSize // 位图自下而上
		for x := 0; x < bw; x++ {
			var o int
			if bpp == 32 {
				o = src + x*4
			} else {
				o = src + x*3
			}
			bl, g, r := p[o], p[o+1], p[o+2]
			a := uint8(255)
			if bpp == 32 {
				// 相当一部分 ICO 的 alpha 全为 0，此时按不透明处理，避免整张透明
				if v := p[o+3]; v != 0 {
					a = v
				}
			}
			out.SetNRGBA(x, y, color.NRGBA{R: r, G: g, B: bl, A: a})
		}
	}

	var buf bytes.Buffer
	if err := png.Encode(&buf, out); err != nil {
		return nil, false
	}
	return buf.Bytes(), true
}

/* ------------------------------ 解析工具 ------------------------------ */

var (
	linkTagRe = regexp.MustCompile(`(?is)<link\b[^>]*>`)
	attrRe    = regexp.MustCompile(`(?is)([a-z_:][-a-z0-9_:.]*)\s*=\s*(?:"([^"]*)"|'([^']*)'|([^\s"'>]+))`)
)

func parseAttrs(tag []byte) map[string]string {
	out := make(map[string]string, 6)
	for _, m := range attrRe.FindAllSubmatch(tag, -1) {
		key := strings.ToLower(string(m[1]))
		val := string(m[2])
		if val == "" {
			val = string(m[3])
		}
		if val == "" {
			val = string(m[4])
		}
		out[key] = val
	}
	return out
}

// parseSiteURL 允许 "github.com"、"https://github.com/login" 这类输入。
// 返回主机名（缓存键）与站点根地址；IP 字面量一律拒绝，不给内网地址任何入口。
func parseSiteURL(raw string) (string, *url.URL, bool) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return "", nil, false
	}
	if !strings.Contains(raw, "://") {
		raw = "https://" + raw
	}
	u, err := url.Parse(raw)
	if err != nil {
		return "", nil, false
	}
	if u.Scheme != "http" && u.Scheme != "https" {
		return "", nil, false
	}
	host := strings.ToLower(u.Hostname())
	if host == "" || !strings.Contains(host, ".") || net.ParseIP(host) != nil {
		return "", nil, false
	}
	base := &url.URL{Scheme: u.Scheme, Host: u.Host, Path: "/"}
	return host, base, true
}

// sameSiteHost 判断两个主机名是否属于同一站点（精确相等或父子域）。
func sameSiteHost(a, b string) bool {
	a = strings.ToLower(strings.TrimSuffix(a, "."))
	b = strings.ToLower(strings.TrimSuffix(b, "."))
	if a == "" || b == "" {
		return false
	}
	return a == b || strings.HasSuffix(a, "."+b) || strings.HasSuffix(b, "."+a)
}

// isPublicIP 只放行全局可路由的公网地址，拒绝回环、私有段、链路本地、
// CGNAT、保留段与文档示例段。
func isPublicIP(ip netip.Addr) bool {
	ip = ip.Unmap()
	if !ip.IsValid() || !ip.IsGlobalUnicast() {
		return false
	}
	if ip.IsPrivate() || ip.IsLoopback() || ip.IsLinkLocalUnicast() ||
		ip.IsLinkLocalMulticast() || ip.IsUnspecified() || ip.IsMulticast() {
		return false
	}
	if ip.Is4() {
		a := ip.As4()
		// 100.64.0.0/10 CGNAT
		if a[0] == 100 && a[1] >= 64 && a[1] <= 127 {
			return false
		}
		// 192.0.0.0/24、198.18.0.0/15、198.51.100.0/24、203.0.113.0/24、240.0.0.0/4
		if a[0] == 192 && a[1] == 0 && a[2] == 0 {
			return false
		}
		if a[0] == 198 && (a[1] == 18 || a[1] == 19) {
			return false
		}
		if (a[0] == 198 && a[1] == 51 && a[2] == 100) || (a[0] == 203 && a[1] == 0 && a[2] == 113) {
			return false
		}
		if a[0] >= 240 {
			return false
		}
	} else {
		a := ip.As16()
		// 2001:db8::/32 文档段
		if a[0] == 0x20 && a[1] == 0x01 && a[2] == 0x0d && a[3] == 0xb8 {
			return false
		}
	}
	return true
}

// faviconSafeDial 在拨号前解析域名并逐个校验 IP，只连已校验的公网地址。
// 直接拨 IP 而非把主机名交回 Dialer，可避免解析与连接之间被 DNS rebinding 替换。
func faviconSafeDial(ctx context.Context, network, addr string) (net.Conn, error) {
	host, port, err := net.SplitHostPort(addr)
	if err != nil {
		return nil, err
	}
	if ip, err := netip.ParseAddr(host); err == nil {
		if !isPublicIP(ip) {
			return nil, fmt.Errorf("favicon: blocked non-public address %q", host)
		}
		var d net.Dialer
		return d.DialContext(ctx, network, net.JoinHostPort(ip.String(), port))
	}
	ips, err := net.DefaultResolver.LookupIPAddr(ctx, host)
	if err != nil {
		return nil, err
	}
	var dialer net.Dialer
	var lastErr error
	for _, candidate := range ips {
		ip, ok := netip.AddrFromSlice(candidate.IP)
		if !ok || !isPublicIP(ip) {
			continue
		}
		conn, err := dialer.DialContext(ctx, network, net.JoinHostPort(ip.String(), port))
		if err == nil {
			return conn, nil
		}
		lastErr = err
	}
	if lastErr != nil {
		return nil, lastErr
	}
	return nil, fmt.Errorf("favicon: no public IP for %q", host)
}
