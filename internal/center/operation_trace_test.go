package center

import (
	"context"
	"strings"
	"testing"
)

func TestOperationStageKeepsBusinessCallers(t *testing.T) {
	logs := captureLog(t)
	operationStageTestCaller(t.Context())
	maintenanceStageTestCaller(t.Context())
	text := logs.String()
	for _, caller := range []string{"operationStageTestCaller", "maintenanceStageTestCaller"} {
		if !strings.Contains(text, caller) {
			t.Fatalf("operation caller %q missing from logs: %s", caller, text)
		}
	}
}

func operationStageTestCaller(ctx context.Context) {
	operationStage(ctx, "admin.notices")(nil)
}

func maintenanceStageTestCaller(ctx context.Context) {
	s := &Server{}
	steps := &maintenanceSteps{}
	s.maintenanceStage(ctx, "worker.maintenance", steps)()
}
