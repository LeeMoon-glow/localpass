package core

import (
	"encoding/xml"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"time"
)

const davPropfind = "PROPFIND"

// fakeWebDAV 极简 WebDAV 服务器，用来验证 ProviderWebDAV 的请求语义。
// 覆盖坚果云等真实服务器会出现的几种情况：401、404、HEAD 不被支持（405）、PUT 覆盖写。
type fakeWebDAV struct {
	mu       sync.Mutex
	user     string
	pass     string
	files    map[string][]byte
	modTime  map[string]time.Time
	disableH bool // true 时 HEAD 返回 405，用于验证 PROPFIND 回退
	readOnly bool // true 时 MKCOL/PUT 返回 403（无写权限）
	// rootNotWritable 模拟坚果云：/dav/ 根目录能读不能直接写，PUT 到根下返回 404
	rootNotWritable bool
	// conflictOnMissingParent 模拟坚果云：父目录不存在时，文件请求（HEAD/GET）返回 409，
	// 而目录探测（PROPFIND）仍返回 404。
	conflictOnMissingParent bool
	dirs                    map[string]bool // 目录集合，模拟「PUT 到不存在的父目录 → 404」
	requests                []string
	srv                     *httptest.Server
}

func newFakeWebDAV(user, pass string) *fakeWebDAV {
	f := &fakeWebDAV{
		user:    user,
		pass:    pass,
		files:   map[string][]byte{},
		modTime: map[string]time.Time{},
		dirs:    map[string]bool{"/": true},
	}
	f.srv = httptest.NewServer(http.HandlerFunc(f.handle))
	return f
}

func (f *fakeWebDAV) URL() string { return f.srv.URL + "/dav/" }

func (f *fakeWebDAV) Close() { f.srv.Close() }

func (f *fakeWebDAV) log(method, path string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.requests = append(f.requests, method+" "+path)
}

func (f *fakeWebDAV) methods() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := make([]string, len(f.requests))
	copy(out, f.requests)
	return out
}

func (f *fakeWebDAV) seeded(path string, data []byte) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.files[path] = data
	f.modTime[path] = time.Now()
}

func (f *fakeWebDAV) putCount() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	n := 0
	for _, r := range f.requests {
		if strings.HasPrefix(r, "PUT ") {
			n++
		}
	}
	return n
}

func (f *fakeWebDAV) get(path string) []byte {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.files[path]
}

func (f *fakeWebDAV) handle(w http.ResponseWriter, r *http.Request) {
	f.log(r.Method, r.URL.Path)

	if u, p, ok := r.BasicAuth(); !ok || u != f.user || p != f.pass {
		w.Header().Set("WWW-Authenticate", `Basic realm="fake"`)
		w.WriteHeader(http.StatusUnauthorized)
		return
	}

	// 与坚果云一致：路径前缀 /dav/
	path := strings.TrimPrefix(r.URL.Path, "/dav")
	if len(path) > 1 {
		path = strings.TrimSuffix(path, "/") // 目录请求常带结尾斜杠，统一归一化
	}
	if path == "" || path == "/" {
		switch r.Method {
		case davPropfind:
			w.WriteHeader(http.StatusMultiStatus)
		case "MKCOL":
			// 与坚果云一致：根目录已存在且不允许重建，返回 403（不是规范里的 405）
			w.WriteHeader(http.StatusForbidden)
		default:
			w.WriteHeader(http.StatusOK)
		}
		return
	}

	if f.conflictOnMissingParent && path != "/" {
		parent := path[:strings.LastIndex(path, "/")]
		if parent == "" {
			parent = "/"
		}
		f.mu.Lock()
		parentExists := f.dirs[parent]
		f.mu.Unlock()
		if !parentExists && r.Method != "MKCOL" {
			if r.Method == davPropfind {
				w.WriteHeader(http.StatusNotFound)
			} else {
				// 坚果云实测：HEAD /dav/未建目录/data.vault → 409
				w.WriteHeader(http.StatusConflict)
			}
			return
		}
	}

	switch r.Method {
	case http.MethodHead:
		if f.disableH {
			w.WriteHeader(http.StatusMethodNotAllowed)
			return
		}
		f.mu.Lock()
		data, ok := f.files[path]
		f.mu.Unlock()
		if !ok {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		w.Header().Set("Content-Length", fmt.Sprint(len(data)))
		w.Header().Set("Last-Modified", time.Now().UTC().Format(http.TimeFormat))
		w.WriteHeader(http.StatusOK)

	case davPropfind:
		f.mu.Lock()
		data, ok := f.files[path]
		mt := f.modTime[path]
		f.mu.Unlock()
		if !ok {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		body := fmt.Sprintf(`<?xml version="1.0" encoding="utf-8"?>
<D:multistatus xmlns:D="DAV:">
  <D:response>
    <D:href>%s</D:href>
    <D:propstat>
      <D:prop>
        <D:getcontentlength>%d</D:getcontentlength>
        <D:getlastmodified>%s</D:getlastmodified>
        <D:resourcetype/>
      </D:prop>
      <D:status>HTTP/1.1 200 OK</D:status>
    </D:propstat>
  </D:response>
</D:multistatus>`, r.URL.Path, len(data), mt.UTC().Format(http.TimeFormat))
		w.Header().Set("Content-Type", "application/xml; charset=utf-8")
		w.WriteHeader(http.StatusMultiStatus)
		io.WriteString(w, strings.TrimSpace(body))

	case http.MethodGet:
		f.mu.Lock()
		data, ok := f.files[path]
		f.mu.Unlock()
		if !ok {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		w.Header().Set("Content-Type", "application/octet-stream")
		w.Write(data)

	case "MKCOL":
		f.mu.Lock()
		if f.readOnly {
			f.mu.Unlock()
			w.WriteHeader(http.StatusForbidden)
			return
		}
		defer f.mu.Unlock()
		if f.dirs[path] {
			w.WriteHeader(http.StatusMethodNotAllowed) // 已存在
			return
		}
		parent := path[:strings.LastIndex(path, "/")]
		if parent == "" {
			parent = "/"
		}
		if !f.dirs[parent] {
			w.WriteHeader(http.StatusConflict) // 父目录缺失
			return
		}
		f.dirs[path] = true
		w.WriteHeader(http.StatusCreated)

	case http.MethodPut:
		f.mu.Lock()
		ro := f.readOnly
		f.mu.Unlock()
		if ro {
			w.WriteHeader(http.StatusForbidden)
			return
		}
		parent := path[:strings.LastIndex(path, "/")]
		if parent == "" {
			parent = "/"
		}
		f.mu.Lock()
		hasParent := f.dirs[parent]
		rootWrite := f.rootNotWritable && parent == "/"
		f.mu.Unlock()
		if !hasParent || rootWrite {
			w.WriteHeader(http.StatusNotFound) // 父目录不存在 / 根目录不可写 → 404，与坚果云一致
			return
		}
		body, _ := io.ReadAll(r.Body)
		f.mu.Lock()
		_, existed := f.files[path]
		f.files[path] = body
		f.modTime[path] = time.Now()
		f.mu.Unlock()
		if existed {
			w.WriteHeader(http.StatusNoContent)
		} else {
			w.WriteHeader(http.StatusCreated)
		}

	case http.MethodDelete:
		f.mu.Lock()
		delete(f.files, path)
		f.mu.Unlock()
		w.WriteHeader(http.StatusNoContent)

	default:
		w.WriteHeader(http.StatusMethodNotAllowed)
	}
}

// 确保 xml 包被使用（PROPFIND 解析测试会用到）
var _ = xml.Unmarshal
