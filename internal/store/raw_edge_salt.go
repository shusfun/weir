package store

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"
)

// 本文件在 SQLite / PostgreSQL 上原子初始化优选路由全局盐：
// Ent 的 Upsert 语义无法表达“ON CONFLICT (kind, key) DO NOTHING 后统一回读胜出值且严禁覆写”，
// 因此按仓库约定以 raw SQL 实现多中心并发幂等写入。

const (
	EdgeRouteSaltResourceKind = "edge-route-salt"
	EdgeRouteSaltResourceKey  = "global"
)

type edgeRouteSaltPayload struct {
	Salt string `json:"salt"`
}

func (s *Store) readEdgeRouteSalt(ctx context.Context) (string, bool, error) {
	query := `SELECT data FROM resources WHERE kind = ` + sqlPlaceholder(s.Driver, 1) + ` AND key = ` + sqlPlaceholder(s.Driver, 2)
	var raw sql.NullString
	err := s.DB.QueryRowContext(ctx, query, EdgeRouteSaltResourceKind, EdgeRouteSaltResourceKey).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		return "", false, nil
	}
	if err != nil {
		return "", false, err
	}
	if !raw.Valid || strings.TrimSpace(raw.String) == "" {
		return "", true, errors.New("edge_route_salt_empty")
	}
	var payload edgeRouteSaltPayload
	if err := json.Unmarshal([]byte(raw.String), &payload); err != nil {
		return "", true, fmt.Errorf("decode edge route salt: %w", err)
	}
	salt := strings.TrimSpace(payload.Salt)
	if salt == "" {
		return "", true, errors.New("edge_route_salt_empty")
	}
	return salt, true, nil
}

// EnsureEdgeRouteSalt 读取或原子创建全局唯一且永不轮换的优选路由前缀派生盐。
func (s *Store) EnsureEdgeRouteSalt(ctx context.Context) (string, error) {
	if salt, ok, err := s.readEdgeRouteSalt(ctx); err != nil {
		return "", err
	} else if ok {
		return salt, nil
	}

	var buf [32]byte
	if _, err := rand.Read(buf[:]); err != nil {
		return "", fmt.Errorf("generate edge route salt: %w", err)
	}
	payloadBytes, err := json.Marshal(edgeRouteSaltPayload{
		Salt: hex.EncodeToString(buf[:]),
	})
	if err != nil {
		return "", fmt.Errorf("marshal edge route salt: %w", err)
	}

	insertSQL := `INSERT INTO resources (kind, key, owner_id, data, created_at) VALUES (` + sqlPlaceholders(s.Driver, 1, 5) + `) ON CONFLICT (kind, key) DO NOTHING`
	if _, err := s.DB.ExecContext(ctx, insertSQL, EdgeRouteSaltResourceKind, EdgeRouteSaltResourceKey, 0, string(payloadBytes), time.Now().UTC()); err != nil {
		return "", fmt.Errorf("insert edge route salt: %w", err)
	}

	salt, ok, err := s.readEdgeRouteSalt(ctx)
	if err != nil {
		return "", err
	}
	if !ok {
		return "", errors.New("edge_route_salt_missing_after_insert")
	}
	return salt, nil
}
