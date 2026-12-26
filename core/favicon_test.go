package core

import (
	"bytes"
	"context"
	"encoding/binary"
	"image/png"
	"net/netip"
	"strings"
	"testing"
)

// buildICO 构造一个 2×2、32 位的 ICO（自下而上存储），用于验证解码路径。
func buildICO() []byte {
	const w, h = 2, 2
	rowSize := ((w*32 + 31) / 32) * 4
	dib := make([]byte, 40+rowSize*h)
	binary.LittleEndian.PutUint32(dib[0:], 40)
	binary.LittleEndian.PutUint32(dib[4:], w)
	binary.LittleEndian.PutUint32(dib[8:], h*2) // ICO 的 biHeight 含掩码
	binary.LittleEndian.PutUint16(dib[12:], 1)
	binary.LittleEndian.PutUint16(dib[14:], 32)

	// 第一行（数据里是图像最底行）：两像素红、绿；第二行（图像顶行）：蓝、白
	set := func(row, col int, r, g, b byte) {
		o := 40 + row*rowSize + col*4
		dib[o], dib[o+1], dib[o+2], dib[o+3] = b, g, r, 255
	}
	set(0, 0, 255, 0, 0)
	set(0, 1, 0, 255, 0)
	set(1, 0, 0, 0, 255)
	set(1, 1, 255, 255, 255)

	ico := make([]byte, 22+len(dib))
	binary.LittleEndian.PutUint16(ico[2:], 1) // type=icon
	binary.LittleEndian.PutUint16(ico[4:], 1) // count
	ico[6], ico[7] = w, h
	binary.LittleEndian.PutUint16(ico[10:], 1) // planes
	binary.LittleEndian.PutUint16(ico[12:], 32)
	binary.LittleEndian.PutUint32(ico[14:], uint32(len(dib)))
	binary.LittleEndian.PutUint32(ico[18:], 22)
	copy(ico[22:], dib)
	return ico
}

func TestICODecodeToPNG(t *testing.T) {
	pngBytes, ok := icoToPNG(buildICO())
	if !ok {
		t.Fatal("ICO 解码失败")
	}
	img, err := png.Decode(bytes.NewReader(pngBytes))
	if err != nil {
		t.Fatalf("解码结果不是合法 PNG: %v", err)
	}
	if b := img.Bounds(); b.Dx() != 2 || b.Dy() != 2 {
		t.Fatalf("尺寸错误: %v", b)
	}

	r, g, b, _ := img.At(0, 0).RGBA() // 左上应为蓝
	if r>>8 != 0 || g>>8 != 0 || b>>8 != 255 {
		t.Errorf("左上像素应为蓝色，实际 r=%d g=%d b=%d", r>>8, g>>8, b>>8)
	}
	r, g, b, _ = img.At(1, 1).RGBA() // 右下应为绿
	if r>>8 != 0 || g>>8 != 255 || b>>8 != 0 {
		t.Errorf("右下像素应为绿色，实际 r=%d g=%d b=%d", r>>8, g>>8, b>>8)
	}
}

func TestNormalizeIcon(t *testing.T) {
	pngBytes, _ := icoToPNG(buildICO())

	cases := []struct {
		name string
		in   []byte
		want string
	}{
		{"ico", buildICO(), "data:image/png;base64,"},
		{"png", pngBytes, "data:image/png;base64,"},
		{"jpeg", []byte{0xFF, 0xD8, 0xFF, 0xE0, 0, 0, 0, 0, 0, 0, 0, 0, 0}, "data:image/jpeg;base64,"},
		{"svg", []byte(`<?xml version="1.0"?><svg xmlns="http://www.w3.org/2000/svg"><rect/></svg>`), "data:image/svg+xml;base64,"},
		{"html", []byte(`<!doctype html><html><body>404</body></html>`), ""},
		{"empty", nil, ""},
	}
	for _, c := range cases {
		got := normalizeIcon(c.in)
		if c.want == "" {
			if got != "" {
				t.Errorf("%s: 期望空串，实际 %q", c.name, got[:min(len(got), 24)])
			}
			continue
		}
		if !strings.HasPrefix(got, c.want) {
			t.Errorf("%s: 期望前缀 %q，实际 %q", c.name, c.want, got[:min(len(got), 32)])
		}
	}
}

func TestParseSiteURL(t *testing.T) {
	cases := []struct {
		in       string
		wantHost string
		ok       bool
	}{
		{"github.com", "github.com", true},
		{"https://www.notion.so/workspace/x", "www.notion.so", true},
		{"http://192.168.1.9:8080/login", "", false}, // SSRF 防护：拒绝 IP 字面量
		{"http://127.0.0.1:8080", "", false},
		{"http://[::1]/", "", false},
		{"", "", false},
		{"localhost", "", false},
		{"ftp://example.com", "", false},
	}
	for _, c := range cases {
		host, base, ok := parseSiteURL(c.in)
		if ok != c.ok || host != c.wantHost {
			t.Errorf("%q: got (%q, %v), want (%q, %v)", c.in, host, ok, c.wantHost, c.ok)
		}
		if ok && base.Path != "/" {
			t.Errorf("%q: base path 应为根路径，实际 %q", c.in, base.Path)
		}
	}
}

func TestParseAttrs(t *testing.T) {
	tag := []byte(`<link rel='shortcut icon' href="/static/fav.png" sizes="64x64">`)
	attrs := parseAttrs(tag)
	if attrs["rel"] != "shortcut icon" || attrs["href"] != "/static/fav.png" || attrs["sizes"] != "64x64" {
		t.Errorf("属性解析错误: %#v", attrs)
	}
}

func TestIsPublicIP(t *testing.T) {
	blocked := []string{
		"127.0.0.1", "10.0.0.1", "172.16.0.1", "172.31.255.254",
		"192.168.1.1", "169.254.169.254", "0.0.0.0", "100.64.0.1",
		"192.0.0.1", "198.18.0.1", "198.51.100.1", "203.0.113.1",
		"224.0.0.1", "240.0.0.1", "::1", "fc00::1", "fe80::1",
		"::ffff:127.0.0.1", "2001:db8::1",
	}
	for _, s := range blocked {
		ip := netip.MustParseAddr(s)
		if isPublicIP(ip) {
			t.Errorf("应拒绝非公网地址 %s", s)
		}
	}
	for _, s := range []string{"1.1.1.1", "8.8.8.8", "93.184.216.34", "2606:2800:220:1:248:1893:25c8:1946"} {
		ip := netip.MustParseAddr(s)
		if !isPublicIP(ip) {
			t.Errorf("应放行公网地址 %s", s)
		}
	}
}

func TestSameSiteHost(t *testing.T) {
	if !sameSiteHost("example.com", "cdn.example.com") || !sameSiteHost("www.example.com", "example.com") {
		t.Error("同站父子域应匹配")
	}
	if sameSiteHost("example.com", "example.com.evil.test") || sameSiteHost("example.com", "evil.example.com.evil.test") {
		t.Error("不同注册域不应匹配")
	}
}

func TestFaviconSafeDialBlocksLoopback(t *testing.T) {
	for _, addr := range []string{"127.0.0.1:1", "localhost:1", "[::1]:1"} {
		conn, err := faviconSafeDial(context.Background(), "tcp", addr)
		if conn != nil {
			conn.Close()
		}
		if err == nil {
			t.Errorf("拨号 %s 应被拒绝", addr)
		}
	}
}

func min(a, b int) int {
	if a < b {
		return a
	}
	return b
}
