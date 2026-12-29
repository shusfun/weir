package gate

import (
	"encoding/json"
	"errors"
	"strings"

	"github.com/shusfun/weir/packages/contracts"
)

func setJSONTaskResult(res *contracts.ActionResult, raw json.RawMessage) error {
	if err := json.Unmarshal(raw, &res.Result); err != nil {
		res.Error = "task_result_invalid"
		return err
	}
	res.OK = true
	return nil
}

func trimTaskErr(msg string) string {
	if len(msg) > 300 {
		msg = msg[:300]
	}
	return msg
}

func cpuTaskError(err error) string {
	var detail *contracts.TaskError
	if errors.As(err, &detail) && detail.Code != "" {
		return detail.Code
	}
	text := ""
	if err != nil {
		text = err.Error()
	}
	switch {
	case strings.Contains(text, "cpu_cgroup_permission"):
		return "cpu_cgroup_permission"
	case strings.Contains(text, "cpu_controller_missing"):
		return "cpu_controller_missing"
	case strings.Contains(text, "cpu_cgroup_not_delegated"):
		return "cpu_cgroup_not_delegated"
	case strings.Contains(text, "cpu_cgroup_unavailable"):
		return "cpu_cgroup_unavailable"
	case strings.Contains(text, "cpu_isolated_process_failed"):
		return "cpu_isolated_process_failed"
	default:
		return "task_execution_failed"
	}
}
