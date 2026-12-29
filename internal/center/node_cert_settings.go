package center

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"

	"github.com/shusfun/weir/internal/store/ent"
	"github.com/shusfun/weir/internal/store/ent/setting"
)

// settingsDecodeError 包装设置行 JSON 编解码失败，便于边界层与 DB 读取故障（503 settings_unavailable）
// 区分并返回 500 settings_unreadable。
type settingsDecodeError struct{ err error }

func (e settingsDecodeError) Error() string { return e.err.Error() }
func (e settingsDecodeError) Unwrap() error { return e.err }

func nodeCertSettingsReason(ctx context.Context, err error) string {
	slog.WarnContext(ctx, "read node cert settings failed", "err", sanitizeReasonError(err))
	var decodeErr settingsDecodeError
	if errors.As(err, &decodeErr) {
		return "节点证书设置已损坏，无法读取"
	}
	return "节点证书设置暂时无法读取"
}

// NodeCertSettings 是节点证书设置。account_key 是加密保存的 ACME 账户私钥，不返回给页面。
type NodeCertSettings struct {
	EdgeDomain string `json:"edge_domain"`
	Email      string `json:"email"`
	Staging    bool   `json:"staging"`
	AccountKey string `json:"account_key,omitempty"`
}

func (s *Server) nodeCertSettings(ctx context.Context) (NodeCertSettings, error) {
	var v NodeCertSettings
	row, err := s.Store.Ent.Setting.Query().Where(setting.KeyEQ(nodeCertSettingKey)).Only(ctx)
	if ent.IsNotFound(err) {
		return v, nil
	}
	if err != nil {
		return v, err
	}
	b, err := json.Marshal(row.Value)
	if err != nil {
		return v, settingsDecodeError{fmt.Errorf("encode node cert settings row: %w", err)}
	}
	if err := json.Unmarshal(b, &v); err != nil {
		return v, settingsDecodeError{fmt.Errorf("decode node cert settings row: %w", err)}
	}
	return v, nil
}

func (s *Server) saveNodeCertSettings(ctx context.Context, v NodeCertSettings) error {
	b, err := json.Marshal(v)
	if err != nil {
		return err
	}
	var m map[string]any
	if err := json.Unmarshal(b, &m); err != nil {
		return err
	}
	return s.Store.Ent.Setting.Create().SetKey(nodeCertSettingKey).SetValue(m).OnConflictColumns(setting.FieldKey).UpdateNewValues().Exec(ctx)
}
