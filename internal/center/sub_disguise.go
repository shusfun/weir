package center

import (
	"context"
	"net/http"
)

var disguisePageHTML = []byte(`<!doctype html><html><head><meta charset="utf-8"><meta name="viewport" content="width=device-width,initial-scale=1"><title>Welcome</title>` +
	`<style>body{margin:0;min-height:100vh;display:grid;place-items:center;font:15px/1.6 system-ui,sans-serif;color:#555;background:#fafafa}</style></head>` +
	`<body><main><h1 style="font-weight:500;color:#333">It works.</h1><p>This site is under construction.</p></main></body></html>`)

// disguised：订阅地址打开了伪装页开关。读取设置失败时显式返回错误，不把未知状态当成关闭伪装。
func (s *Server) disguised(ctx context.Context) (bool, error) {
	g, err := s.subscriptionSettings(ctx)
	if err != nil {
		return false, err
	}
	return g.Disguise, nil
}

func writeDisguisePage(w http.ResponseWriter) {
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(disguisePageHTML)
}
