package store

import (
	"context"
	"crypto/tls"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"sync"
	"time"

	entsql "entgo.io/ent/dialect/sql"
	"github.com/redis/go-redis/v9"

	"github.com/shusfun/weir/internal/store/ent"
	"github.com/shusfun/weir/internal/store/ent/kv"
	"github.com/shusfun/weir/internal/store/ent/predicate"
)

// KV 是会话、限速、一次性凭证等短期数据的存储。ttl 为 0 表示不过期。
// 键由调用方给出（不含前缀）；Redis 实现统一加 weir:（或 weir:<namespace>:）前缀，只触及本项目的键。
type KV interface {
	Get(ctx context.Context, key string) (string, bool, error)
	// TTL 返回键的剩余过期时间。键不存在或已过期时返回 (0, false, nil)；
	// 键存在且永不过期时返回 (0, true, nil)；有限过期时返回正时长与 true。
	TTL(ctx context.Context, key string) (time.Duration, bool, error)
	MGet(ctx context.Context, keys ...string) (map[string]string, error)
	Set(ctx context.Context, key, value string, ttl time.Duration) error
	// SetNX 仅在键不存在（或已过期）时写入，返回是否写入成功。
	SetNX(ctx context.Context, key, value string, ttl time.Duration) (bool, error)
	// GetDel 原子地读取并删除，用于一次性凭证。
	GetDel(ctx context.Context, key string) (string, bool, error)
	Del(ctx context.Context, keys ...string) error
	// DelPrefix 删除所有以 prefix 为前缀的键（不含存储前缀）。prefix 不能为空。
	DelPrefix(ctx context.Context, prefix string) error
	// DelIfValue 仅当键存在（且未过期）且值等于 value 时原子删除，返回是否删除成功。
	DelIfValue(ctx context.Context, key, value string) (bool, error)
	// Incr 原子加一；键首次出现时设置 ttl。用于限速计数。
	Incr(ctx context.Context, key string, ttl time.Duration) (int64, error)
	// IncrBy 原子加 delta；键首次出现时设置 ttl。用于按天累计的流量。
	IncrBy(ctx context.Context, key string, delta int64, ttl time.Duration) (int64, error)
	// Keys 列出指定前缀的键（不含存储前缀），最多 limit 个；超出返回 ErrTooMany。
	Keys(ctx context.Context, prefix string, limit int) ([]string, error)
	// KeysPage 按稳定游标列出指定前缀的一页键。空游标表示第一页，空 nextCursor 表示结束。
	KeysPage(ctx context.Context, prefix, cursor string, limit int) (keys []string, nextCursor string, err error)
	Ping(ctx context.Context) error
}

var ErrTooMany = errors.New("kv: too many keys")

const (
	redisRootPrefix      = "weir:"
	maxRedisNamespaceLen = 63
)

func (c RedisConfig) keyPrefix() (string, error) {
	return redisKeyPrefix(c.Namespace)
}

func redisKeyPrefix(ns string) (string, error) {
	if ns == "" {
		return redisRootPrefix, nil
	}
	if len(ns) > maxRedisNamespaceLen {
		return "", errors.New("invalid redis namespace: exceeds 63 characters")
	}
	for i := 0; i < len(ns); i++ {
		ch := ns[i]
		isLowerOrDigit := (ch >= 'a' && ch <= 'z') || (ch >= '0' && ch <= '9')
		if i == 0 {
			if !isLowerOrDigit {
				return "", errors.New("invalid redis namespace: must start with lowercase letter or digit")
			}
			continue
		}
		if !isLowerOrDigit && ch != '-' && ch != '_' {
			return "", errors.New("invalid redis namespace: only lowercase letters, digits, '-' and '_' are allowed")
		}
	}
	return redisRootPrefix + ns + ":", nil
}

func redisTLS() *tls.Config { return &tls.Config{MinVersion: tls.VersionTLS12} }

type redisKV struct {
	c      *redis.Client
	prefix string
}

func newRedisKV(c *redis.Client, prefix string) redisKV {
	return redisKV{c: c, prefix: prefix}
}

func (r redisKV) Get(ctx context.Context, key string) (string, bool, error) {
	v, err := r.c.Get(ctx, r.prefix+key).Result()
	if errors.Is(err, redis.Nil) {
		return "", false, nil
	}
	return v, err == nil, err
}

func (r redisKV) TTL(ctx context.Context, key string) (time.Duration, bool, error) {
	d, err := r.c.PTTL(ctx, r.prefix+key).Result()
	if err != nil {
		return 0, false, err
	}
	switch d {
	case -2:
		return 0, false, nil
	case -1:
		return 0, true, nil
	default:
		if d <= 0 {
			return 0, false, nil
		}
		return d, true, nil
	}
}

func (r redisKV) MGet(ctx context.Context, keys ...string) (map[string]string, error) {
	keys = uniqueKVKeys(keys)
	out := make(map[string]string, len(keys))
	if len(keys) == 0 {
		return out, nil
	}
	pipe := r.c.Pipeline()
	commands := make([]*redis.StringCmd, len(keys))
	for i, key := range keys {
		commands[i] = pipe.Get(ctx, r.prefix+key)
	}
	execErr := func() error {
		_, err := pipe.Exec(ctx)
		return err
	}()
	for i, command := range commands {
		value, err := command.Result()
		if errors.Is(err, redis.Nil) {
			continue
		}
		if err != nil {
			return nil, err
		}
		out[keys[i]] = value
	}
	if execErr != nil && !errors.Is(execErr, redis.Nil) {
		return nil, execErr
	}
	return out, nil
}

func uniqueKVKeys(keys []string) []string {
	seen := make(map[string]bool, len(keys))
	out := make([]string, 0, len(keys))
	for _, key := range keys {
		if !seen[key] {
			seen[key] = true
			out = append(out, key)
		}
	}
	return out
}

func (r redisKV) Set(ctx context.Context, key, value string, ttl time.Duration) error {
	return r.c.Set(ctx, r.prefix+key, value, ttl).Err()
}

func (r redisKV) SetNX(ctx context.Context, key, value string, ttl time.Duration) (bool, error) {
	return r.c.SetNX(ctx, r.prefix+key, value, ttl).Result()
}

func (r redisKV) GetDel(ctx context.Context, key string) (string, bool, error) {
	v, err := r.c.GetDel(ctx, r.prefix+key).Result()
	if errors.Is(err, redis.Nil) {
		return "", false, nil
	}
	return v, err == nil, err
}

func (r redisKV) Del(ctx context.Context, keys ...string) error {
	if len(keys) == 0 {
		return nil
	}
	full := make([]string, len(keys))
	for i, k := range keys {
		full[i] = r.prefix + k
	}
	return r.c.Del(ctx, full...).Err()
}

func (r redisKV) DelPrefix(ctx context.Context, prefix string) error {
	if prefix == "" {
		return errors.New("kv: empty prefix")
	}
	fullPrefix := r.prefix + prefix
	pattern := r.prefix + escapeGlob(prefix) + "*"
	var cursor uint64
	const batchLimit = 200
	var batch []string
	flush := func() error {
		if len(batch) == 0 {
			return nil
		}
		err := r.c.Del(ctx, batch...).Err()
		batch = batch[:0]
		return err
	}
	for {
		keys, next, err := r.c.Scan(ctx, cursor, pattern, batchLimit).Result()
		if err != nil {
			return err
		}
		for _, k := range keys {
			if !strings.HasPrefix(k, fullPrefix) {
				continue
			}
			batch = append(batch, k)
			if len(batch) >= batchLimit {
				if err := flush(); err != nil {
					return err
				}
			}
		}
		if next == 0 {
			return flush()
		}
		cursor = next
	}
}

// delIfValueScript 仅在当前值与调用方持有的值完全相等时删除键，避免过期后误删新持有者。
var delIfValueScript = redis.NewScript(`if redis.call('GET',KEYS[1])==ARGV[1] then return redis.call('DEL',KEYS[1]) else return 0 end`)

func (r redisKV) DelIfValue(ctx context.Context, key, value string) (bool, error) {
	n, err := delIfValueScript.Run(ctx, r.c, []string{r.prefix + key}, value).Int64()
	if err != nil {
		return false, err
	}
	return n == 1, nil
}

// 只用专用 ACL 允许的命令（INCR / EXPIRE），过期时间按秒向上取整。
var incrWithTTL = redis.NewScript(`local n=redis.call('INCR',KEYS[1]);if n==1 and tonumber(ARGV[1])>0 then redis.call('EXPIRE',KEYS[1],ARGV[1]) end;return n`)

func (r redisKV) Incr(ctx context.Context, key string, ttl time.Duration) (int64, error) {
	seconds := int64(0)
	if ttl > 0 {
		seconds = int64((ttl + time.Second - 1) / time.Second)
	}
	return incrWithTTL.Run(ctx, r.c, []string{r.prefix + key}, seconds).Int64()
}

// incrByWithTTL 只用 get / set / pttl / expire（受限的 ACL 用户也有这些命令），在脚本里原子地完成：
// 键已存在时保留剩余时间，首次出现时设置 ttl。
var incrByWithTTL = redis.NewScript(`local k=KEYS[1];local n=tonumber(redis.call('GET',k) or '0')+tonumber(ARGV[1]);local t=redis.call('PTTL',k);if t>0 then redis.call('SET',k,n,'PX',t) else redis.call('SET',k,n);if t==-2 and tonumber(ARGV[2])>0 then redis.call('EXPIRE',k,ARGV[2]) end end;return n`)

func (r redisKV) IncrBy(ctx context.Context, key string, delta int64, ttl time.Duration) (int64, error) {
	seconds := int64(0)
	if ttl > 0 {
		seconds = int64((ttl + time.Second - 1) / time.Second)
	}
	return incrByWithTTL.Run(ctx, r.c, []string{r.prefix + key}, delta, seconds).Int64()
}

func (r redisKV) Keys(ctx context.Context, prefix string, limit int) ([]string, error) {
	var out []string
	iter := r.c.Scan(ctx, 0, r.prefix+escapeGlob(prefix)+"*", 200).Iterator()
	for iter.Next(ctx) {
		if len(out) >= limit {
			return nil, ErrTooMany
		}
		out = append(out, strings.TrimPrefix(iter.Val(), r.prefix))
	}
	return out, iter.Err()
}

type redisKeysPageCursor struct {
	Prefix     string   `json:"prefix"`
	ScanCursor uint64   `json:"scan_cursor"`
	Pending    []string `json:"pending,omitempty"`
}

func (r redisKV) KeysPage(ctx context.Context, prefix, cursor string, limit int) ([]string, string, error) {
	if limit < 1 || limit > 10000 {
		return nil, "", errors.New("invalid kv page limit")
	}
	state := redisKeysPageCursor{}
	if cursor != "" {
		if len(cursor) > 1<<20 {
			return nil, "", errors.New("invalid kv page cursor")
		}
		decoded, err := base64.RawURLEncoding.DecodeString(cursor)
		if err != nil || json.Unmarshal(decoded, &state) != nil {
			return nil, "", errors.New("invalid kv page cursor")
		}
		if state.Prefix != prefix {
			return nil, "", errors.New("invalid kv page cursor")
		}
	} else {
		state.Prefix = prefix
	}
	pattern := r.prefix + escapeGlob(prefix) + "*"
	keys := make([]string, 0, limit)
	for len(keys) < limit {
		if len(state.Pending) == 0 {
			page, next, err := r.c.Scan(ctx, state.ScanCursor, pattern, int64(limit-len(keys))).Result()
			if err != nil {
				return nil, "", err
			}
			state.ScanCursor = next
			state.Pending = page
		}
		for len(state.Pending) > 0 && len(keys) < limit {
			keys = append(keys, strings.TrimPrefix(state.Pending[0], r.prefix))
			state.Pending = state.Pending[1:]
		}
		if state.ScanCursor == 0 && len(state.Pending) == 0 {
			return keys, "", nil
		}
	}
	encoded, err := json.Marshal(state)
	if err != nil {
		return nil, "", err
	}
	return keys, base64.RawURLEncoding.EncodeToString(encoded), nil
}

func (r redisKV) Ping(ctx context.Context) error { return r.c.Ping(ctx).Err() }

func escapeGlob(s string) string {
	return strings.NewReplacer(`\`, `\\`, "*", `\*`, "?", `\?`, "[", `\[`, "]", `\]`).Replace(s)
}

// sqliteKV 是单机模式的内置缓存：数据库里一张 kv 表，重启不丢会话。
// 过期在读取时判断，后台维护按批清理。条件写入与计数在 raw_kv.go。
type sqliteKV struct {
	ent       *ent.Client
	db        *sql.DB
	mu        sync.Mutex
	lastPurge time.Time
	interval  time.Duration
	batch     int
}

func expiry(ttl time.Duration) int64 {
	if ttl <= 0 {
		return 0
	}
	return time.Now().Add(ttl).UnixMilli()
}

// live 是未过期的键：不过期，或到期时间晚于现在。
func live() predicate.KV {
	return kv.Or(kv.ExpiresAt(0), kv.ExpiresAtGT(time.Now().UnixMilli()))
}

func (s *sqliteKV) Get(ctx context.Context, key string) (string, bool, error) {
	row, err := s.ent.KV.Query().Where(kv.ID(key), live()).Only(ctx)
	if ent.IsNotFound(err) {
		return "", false, nil
	}
	if err != nil {
		return "", false, err
	}
	return row.Value, true, nil
}

func (s *sqliteKV) TTL(ctx context.Context, key string) (time.Duration, bool, error) {
	row, err := s.ent.KV.Query().Where(kv.ID(key), live()).Only(ctx)
	if ent.IsNotFound(err) {
		return 0, false, nil
	}
	if err != nil {
		return 0, false, err
	}
	if row.ExpiresAt == 0 {
		return 0, true, nil
	}
	remaining := time.Until(time.UnixMilli(row.ExpiresAt))
	if remaining <= 0 {
		return 0, false, nil
	}
	return remaining, true, nil
}

func (s *sqliteKV) MGet(ctx context.Context, keys ...string) (map[string]string, error) {
	keys = uniqueKVKeys(keys)
	out := make(map[string]string, len(keys))
	valid := live()
	for chunk := range slices.Chunk(keys, 500) {
		rows, err := s.ent.KV.Query().Where(kv.IDIn(chunk...), valid).All(ctx)
		if err != nil {
			return nil, err
		}
		for _, row := range rows {
			out[row.ID] = row.Value
		}
	}
	return out, nil
}

func (s *sqliteKV) Set(ctx context.Context, key, value string, ttl time.Duration) error {
	return s.ent.KV.Create().SetID(key).SetValue(value).SetExpiresAt(expiry(ttl)).
		OnConflictColumns(kv.FieldID).UpdateNewValues().Exec(ctx)
}

// GetDel 在一个事务里读出并删除；SQLite 只有一个写连接，读写之间不会插入其他写入。
func (s *sqliteKV) GetDel(ctx context.Context, key string) (value string, found bool, err error) {
	tx, err := s.ent.Tx(ctx)
	if err != nil {
		return "", false, err
	}
	defer func() {
		if err != nil {
			err = errors.Join(err, tx.Rollback())
		}
	}()
	row, err := tx.KV.Query().Where(kv.ID(key), live()).Only(ctx)
	if ent.IsNotFound(err) {
		return "", false, tx.Commit()
	}
	if err != nil {
		return "", false, err
	}
	if _, err = tx.KV.Delete().Where(kv.ID(key)).Exec(ctx); err != nil {
		return "", false, err
	}
	return row.Value, true, tx.Commit()
}

func (s *sqliteKV) Del(ctx context.Context, keys ...string) error {
	if len(keys) == 0 {
		return nil
	}
	_, err := s.ent.KV.Delete().Where(kv.IDIn(keys...)).Exec(ctx)
	return err
}

func (s *sqliteKV) DelPrefix(ctx context.Context, prefix string) error {
	if prefix == "" {
		return errors.New("kv: empty prefix")
	}
	_, err := s.ent.KV.Delete().Where(kv.IDGTE(prefix), kv.IDLT(prefix+"\U0010ffff")).Exec(ctx)
	return err
}

func (s *sqliteKV) Keys(ctx context.Context, prefix string, limit int) ([]string, error) {
	out, err := s.ent.KV.Query().Where(kv.IDGTE(prefix), kv.IDLT(prefix+"\U0010ffff"), live()).
		Order(kv.ByID()).Limit(limit + 1).IDs(ctx)
	if err != nil {
		return nil, err
	}
	if len(out) > limit {
		return nil, ErrTooMany
	}
	return out, nil
}

func (s *sqliteKV) KeysPage(ctx context.Context, prefix, cursor string, limit int) ([]string, string, error) {
	if limit < 1 || limit > 10000 {
		return nil, "", errors.New("invalid kv page limit")
	}
	query := s.ent.KV.Query().Where(kv.IDGTE(prefix), kv.IDLT(prefix+"\U0010ffff"), live())
	if cursor != "" {
		query = query.Where(kv.IDGT(cursor))
	}
	out, err := query.Order(kv.ByID()).Limit(limit + 1).IDs(ctx)
	if err != nil {
		return nil, "", err
	}
	if len(out) <= limit {
		return out, "", nil
	}
	return out[:limit], out[limit-1], nil
}

func (s *sqliteKV) Ping(ctx context.Context) error { return s.db.PingContext(ctx) }

func (s *sqliteKV) purge(ctx context.Context) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	interval, batch := s.interval, s.batch
	if interval == 0 {
		interval = time.Minute
	}
	if batch == 0 {
		batch = 500
	}
	if time.Since(s.lastPurge) < interval {
		return nil
	}
	now := time.Now().UnixMilli()
	_, err := s.ent.KV.Delete().Where(func(sel *entsql.Selector) {
		d := entsql.Dialect(sel.Dialect())
		r := d.Table(kv.Table).As("r")
		expired := d.Select(r.C(kv.FieldID)).From(r).
			Where(entsql.And(entsql.GT(r.C(kv.FieldExpiresAt), 0), entsql.LTE(r.C(kv.FieldExpiresAt), now))).
			OrderBy(r.C(kv.FieldExpiresAt)).Limit(batch)
		sel.Where(entsql.In(sel.C(kv.FieldID), expired))
	}).Exec(ctx)
	if err == nil {
		s.lastPurge = time.Now()
	}
	return err
}
