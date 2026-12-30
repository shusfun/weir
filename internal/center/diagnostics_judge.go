package center

import (
	"context"

	"github.com/shusfun/weir/internal/diagnostic"
)

func (s *Server) judgeDiagnosticEntry(ctx context.Context, e *diagnostic.Entry) error {
	j, _, err := s.readJudgeSettings(ctx)
	if err != nil {
		return err
	}
	e.Title, e.Expected, e.Actual = "判断模型状态", "配置有效且最近真实调用成功", "observed"
	e.Evidence = judgeDiagnosticEvidence(j)
	e.Evidence["status"] = diagnosticComponent(s.judgeHealthSnapshot(ctx), "judge", e.ExternalData)
	e.Evidence["source"] = diagnosticSources["center.judgeClassify"]
	if j.Model != "" {
		e.ExternalData["judge.configured_model"] = diagnostic.Text(j.Model)
	}
	e.Limitations = append(e.Limitations, "不含 API Key；仅反映最近一次真实调用的内存结果，不做后台探测。")
	e.Reproduction = regression("go test ./internal/center -run '^TestJudge' -count=1", "判断客户端与接口的合成回归，不调用真实外部模型")
	return nil
}
