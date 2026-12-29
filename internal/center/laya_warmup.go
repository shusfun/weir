package center

import (
	"context"

	"github.com/shusfun/weir/packages/laya"
)

func (s *Server) warmupLayaClient(ctx context.Context, client laya.Client, traceID, model string) error {
	warmup, err := s.layaWarmupDuration(ctx)
	if err != nil {
		return err
	}
	_, err = client.Warmup(laya.WithTrace(ctx, traceID), laya.Request{
		Model: model + "@sha256:" + laya.ModelManifestSHA256,
		State: "The service is answering a synthetic health check.",
		Questions: map[string]laya.Question{
			"health": {
				Type:     laya.AnswerChoice,
				Criteria: map[string]string{"ready": "The service answered the health check.", "unknown": "The service state is unclear."},
			},
		},
	}, warmup)
	return err
}
