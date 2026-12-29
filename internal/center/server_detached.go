package center

import (
	"bytes"
	"context"
	"io"
	"net/http"
	"sync"

	"github.com/gin-gonic/gin"
)

// detachedRecorder 是用于进程内/后台任务调用的轻量级 ResponseRecorder，
// 避免生产代码依赖 net/http/httptest。
type detachedRecorder struct {
	Code   int
	header http.Header
	Body   *bytes.Buffer
	wrote  bool
}

func newDetachedRecorder() *detachedRecorder {
	return &detachedRecorder{
		Code:   http.StatusOK,
		header: make(http.Header),
		Body:   &bytes.Buffer{},
	}
}

func (r *detachedRecorder) Header() http.Header {
	if r.header == nil {
		r.header = make(http.Header)
	}
	return r.header
}

func (r *detachedRecorder) WriteHeader(code int) {
	if r.wrote {
		return
	}
	if code > 0 {
		r.Code = code
	}
	r.wrote = true
}

func (r *detachedRecorder) Write(p []byte) (int, error) {
	if !r.wrote {
		r.WriteHeader(http.StatusOK)
	}
	return r.Body.Write(p)
}

func (r *detachedRecorder) WriteString(s string) (int, error) {
	if !r.wrote {
		r.WriteHeader(http.StatusOK)
	}
	return r.Body.WriteString(s)
}

func (r *detachedRecorder) Flush() {
	if !r.wrote {
		r.WriteHeader(http.StatusOK)
	}
}

var (
	detachedBaseOnce sync.Once
	detachedBaseCtx  *gin.Context
)

// newDetachedContext 创建一个不依赖请求连接且不构造测试上下文的隔离 gin 上下文。
// 共享的基础上下文仅初始化一次（配置回环 TrustedProxies），每次调用通过 Copy 获取独立 Keys/Params/Writer。
func newDetachedContext(req *http.Request) (*gin.Context, *detachedRecorder) {
	detachedBaseOnce.Do(func() {
		r := gin.New()
		_ = r.SetTrustedProxies([]string{"127.0.0.1", "::1"})
		r.GET("/", func(c *gin.Context) {
			detachedBaseCtx = c.Copy()
		})
		initReq, err := http.NewRequest(http.MethodGet, "/", nil)
		if err != nil {
			panic("build detached base request: " + err.Error())
		}
		r.ServeHTTP(newDetachedRecorder(), initReq)
	})
	w := newDetachedRecorder()
	c := detachedBaseCtx.Copy()
	c.Writer = newDetachedResponseWriter(w)
	c.Request = req
	return c, w
}

func newDetachedJSONContext(ctx context.Context, method, target string, body io.Reader) (*gin.Context, *detachedRecorder, error) {
	req, err := http.NewRequestWithContext(ctx, method, target, body)
	if err != nil {
		return nil, nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	c, w := newDetachedContext(req)
	return c, w, nil
}

func newDetachedSystemContext(ctx context.Context) *gin.Context {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "/internal", nil)
	if err != nil {
		panic("build system actor request: " + err.Error())
	}
	req.RemoteAddr = "127.0.0.1:0"
	c, _ := newDetachedContext(req)
	return c
}
