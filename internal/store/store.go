// Package store 打开中心的数据存储：PostgreSQL + Redis，或只用 SQLite（内置缓存）。
// 业务代码只依赖 Ent 客户端、KV 与 Locker 三个接口，不感知具体后端。
package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"

	"entgo.io/ent/dialect"
	entsql "entgo.io/ent/dialect/sql"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/stdlib"
	"github.com/redis/go-redis/v9"
	_ "modernc.org/sqlite"

	"github.com/shusfun/weir/internal/store/ent"
	"github.com/shusfun/weir/internal/taskqueue"
)

const (
	DriverPostgres        = "postgres"
	DriverSQLite          = "sqlite"
	DefaultPostgresSchema = "weir"
	maxPostgresSchemaLen  = 63
	redisRootPrefix       = "weir:"
	maxRedisNamespaceLen  = 63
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

// Config 由初始化向导写入中心配置文件。
type Config struct {
	Driver      string            `json:"driver"`
	SQLitePath  string            `json:"sqlite_path,omitempty"`
	Postgres    PostgresConfig    `json:"postgres,omitempty"`
	Redis       RedisConfig       `json:"redis,omitempty"`
	Maintenance MaintenanceConfig `json:"maintenance,omitempty"`
}

type PostgresConfig struct {
	Host               string     `json:"host"`
	Port               int        `json:"port"`
	User               string     `json:"user"`
	Password           string     `json:"password"`
	Database           string     `json:"database"`
	Schema             string     `json:"schema,omitempty"`
	SSLMode            string     `json:"ssl_mode"`
	Pool               PoolConfig `json:"pool,omitempty"`
	LockPool           PoolConfig `json:"lock_pool,omitempty"`
	StatementTimeoutMS int        `json:"statement_timeout_ms,omitempty"`
	LockTimeoutMS      int        `json:"lock_timeout_ms,omitempty"`
}

type RedisConfig struct {
	Address        string `json:"address"`
	Username       string `json:"username"`
	Password       string `json:"password"`
	Namespace      string `json:"namespace,omitempty"`
	TLS            bool   `json:"tls"`
	PoolSize       int    `json:"pool_size,omitempty"`
	MinIdleConns   int    `json:"min_idle_conns,omitempty"`
	DialTimeoutMS  int    `json:"dial_timeout_ms,omitempty"`
	ReadTimeoutMS  int    `json:"read_timeout_ms,omitempty"`
	WriteTimeoutMS int    `json:"write_timeout_ms,omitempty"`
	PoolTimeoutMS  int    `json:"pool_timeout_ms,omitempty"`
}

// Store 是中心持有的全部存储句柄。
type Store struct {
	Driver        string
	DB            *sql.DB
	Ent           *ent.Client
	KV            KV
	Transient     Transient
	Lock          Locker
	Tasks         *taskqueue.Queue
	Notifications *Notifications
	closer        func() error
	redis         *redis.Client
	schema        string
}

func (c PostgresConfig) schemaName() (string, error) {
	return postgresSchemaName(c.Schema)
}

func postgresSchemaName(s string) (string, error) {
	if s == "" {
		return DefaultPostgresSchema, nil
	}
	if len(s) > maxPostgresSchemaLen {
		return "", errors.New("invalid postgres schema: exceeds 63 characters")
	}
	if !strings.HasPrefix(s, DefaultPostgresSchema) {
		return "", errors.New("invalid postgres schema: must start with \"weir\"")
	}
	for i := 0; i < len(s); i++ {
		ch := s[i]
		if !((ch >= 'a' && ch <= 'z') || (ch >= '0' && ch <= '9') || ch == '_') {
			return "", errors.New("invalid postgres schema: only lowercase letters, digits and '_' are allowed")
		}
	}
	return s, nil
}

func quotePGIdent(ident string) string {
	return pgx.Identifier{ident}.Sanitize()
}

func (c Config) Validate() error {
	if _, err := c.Postgres.schemaName(); err != nil {
		return err
	}
	if err := c.Postgres.Pool.validate(); err != nil {
		return err
	}
	if err := c.Postgres.LockPool.validate(); err != nil {
		return err
	}
	if c.Postgres.StatementTimeoutMS < 0 || c.Postgres.StatementTimeoutMS > 3600000 || c.Postgres.LockTimeoutMS < 0 || c.Postgres.LockTimeoutMS > 3600000 {
		return errors.New("invalid PostgreSQL timeout")
	}
	if c.Maintenance.KVBatch < 0 || c.Maintenance.KVBatch > 10000 || c.Maintenance.RecordBatch < 0 || c.Maintenance.RecordBatch > 10000 || c.Maintenance.KVIntervalSeconds < 0 || c.Maintenance.KVIntervalSeconds > 86400 {
		return errors.New("invalid maintenance limits")
	}
	if _, err := c.Redis.keyPrefix(); err != nil {
		return err
	}
	if c.Redis.PoolSize < 0 || c.Redis.PoolSize > 256 || c.Redis.MinIdleConns < 0 || c.Redis.MinIdleConns > 256 || c.Redis.PoolSize > 0 && c.Redis.MinIdleConns > c.Redis.PoolSize {
		return errors.New("invalid Redis pool limits")
	}
	for _, ms := range []int{c.Redis.DialTimeoutMS, c.Redis.ReadTimeoutMS, c.Redis.WriteTimeoutMS, c.Redis.PoolTimeoutMS} {
		if ms < 0 || ms > 300000 {
			return errors.New("invalid Redis timeout")
		}
	}
	switch c.Driver {
	case DriverSQLite:
		if c.SQLitePath == "" || !filepath.IsAbs(c.SQLitePath) {
			return errors.New("sqlite_path must be an absolute path")
		}
	case DriverPostgres:
		if c.Postgres.Host == "" || c.Postgres.Database == "" || c.Postgres.User == "" {
			return errors.New("postgres host, database and user are required")
		}
		if c.Redis.Address == "" {
			return errors.New("redis address is required with postgres")
		}
	default:
		return errors.New("driver must be postgres or sqlite")
	}
	return nil
}

// Open 连接存储、建表并返回可用句柄；失败时释放已打开的资源。
func Open(ctx context.Context, c Config) (*Store, error) {
	if err := c.Validate(); err != nil {
		return nil, err
	}
	var s *Store
	var err error
	if c.Driver == DriverSQLite {
		s, err = openSQLite(ctx, c.SQLitePath)
	} else {
		s, err = openPostgres(ctx, c)
	}
	if err == nil {
		s.Tasks.PruneBatch = c.Maintenance.Effective().RecordBatch
		s.observeGateReads()
		if kv, ok := s.KV.(*sqliteKV); ok {
			kv.interval = time.Duration(c.Maintenance.KVIntervalSeconds) * time.Second
			kv.batch = c.Maintenance.KVBatch
		}
	}
	return s, err
}

func (s *Store) Close() error {
	var errs []error
	if s.Notifications != nil {
		s.Notifications.Close()
	}
	if s.Ent != nil {
		errs = append(errs, s.Ent.Close())
	}
	if s.closer != nil {
		errs = append(errs, s.closer())
	}
	return errors.Join(errs...)
}

// Ping 用于健康检查：数据库与缓存都必须可用。
func (s *Store) Ping(ctx context.Context) error {
	if err := s.DB.PingContext(ctx); err != nil {
		return err
	}
	return s.KV.Ping(ctx)
}

// Check 只测试连通性，不建表、不写数据，供初始化向导的「测试连接」使用。
func Check(ctx context.Context, c Config) error {
	if err := c.Validate(); err != nil {
		return err
	}
	if c.Driver == DriverSQLite {
		dir := filepath.Dir(c.SQLitePath)
		if err := os.MkdirAll(dir, 0700); err != nil {
			return err
		}
		probe, err := os.CreateTemp(dir, ".weir-probe-*")
		if err != nil {
			return err
		}
		probe.Close()
		return os.Remove(probe.Name())
	}
	db, err := openPostgresProbe(c.Postgres)
	if err != nil {
		return err
	}
	defer db.Close()
	if err = db.PingContext(ctx); err != nil {
		return fmt.Errorf("%w: %w", ErrPostgresUnavailable, err)
	}
	rdb := newRedisClient(c.Redis)
	defer rdb.Close()
	if err = rdb.Ping(ctx).Err(); err != nil {
		return fmt.Errorf("%w: %w", ErrRedisUnavailable, err)
	}
	return nil
}

var (
	ErrPostgresUnavailable = errors.New("postgres unavailable")
	ErrRedisUnavailable    = errors.New("redis unavailable")
	// ErrExistingData 表示目标存储里已有 Weir 账户，不能在上面重新初始化。
	ErrExistingData = errors.New("store already holds Weir accounts")
)

func postgresDSN(p PostgresConfig) string {
	if p.Port == 0 {
		p.Port = 5432
	}
	if p.SSLMode == "" {
		p.SSLMode = "disable"
	}
	u := &url.URL{Scheme: "postgres", Host: net.JoinHostPort(p.Host, fmt.Sprint(p.Port)), Path: "/" + p.Database, User: url.UserPassword(p.User, p.Password)}
	q := u.Query()
	q.Set("sslmode", p.SSLMode)
	q.Set("connect_timeout", "5")
	u.RawQuery = q.Encode()
	return u.String()
}

func openSQLite(ctx context.Context, path string) (*Store, error) {
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		return nil, err
	}
	db, err := openSQLiteDB(path)
	if err != nil {
		return nil, err
	}
	// SQLite 单写者：一个连接即可避免 SQLITE_BUSY，读写都经由同一连接串行。
	db.SetMaxOpenConns(sqliteMaxOpenConns)
	client := ent.NewClient(ent.Driver(measuredDriver{entsql.OpenDB(dialect.SQLite, db)}))
	registerLinkHooks(client)
	s := &Store{Driver: DriverSQLite, DB: db, Ent: client, Lock: newLocalLocker(), Transient: &memoryTransient{}, closer: db.Close}
	s.Tasks = &taskqueue.Queue{Ent: client, Dialect: dialect.SQLite, Lock: s.Lock}
	if err = s.migrate(ctx, path); err != nil {
		s.Close()
		return nil, err
	}
	s.Notifications, _ = newNotifications(context.Background(), nil, redisRootPrefix)
	return s, nil
}

func openPostgres(ctx context.Context, c Config) (*Store, error) {
	schema, err := c.Postgres.schemaName()
	if err != nil {
		return nil, err
	}
	prefix, err := c.Redis.keyPrefix()
	if err != nil {
		return nil, err
	}
	pc, err := pgx.ParseConfig(postgresDSN(c.Postgres))
	if err != nil {
		return nil, errors.New("invalid PostgreSQL configuration")
	}
	// 只使用以 weir 开头的独立 schema，不触碰共享实例中的其他数据。
	pc.RuntimeParams["search_path"] = quotePGIdent(schema)
	pc.RuntimeParams["application_name"] = "weir"
	if c.Postgres.StatementTimeoutMS > 0 {
		pc.RuntimeParams["statement_timeout"] = fmt.Sprint(c.Postgres.StatementTimeoutMS)
	}
	if c.Postgres.LockTimeoutMS > 0 {
		pc.RuntimeParams["lock_timeout"] = fmt.Sprint(c.Postgres.LockTimeoutMS)
	}
	db := stdlib.OpenDB(*pc)
	c.Postgres.Pool.apply(db)
	ping, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	if err = db.PingContext(ping); err != nil {
		db.Close()
		return nil, fmt.Errorf("%w: %w", ErrPostgresUnavailable, err)
	}
	if err = createWeirSchema(ctx, db, schema); err != nil {
		db.Close()
		return nil, fmt.Errorf("create postgres schema %q: %w", schema, err)
	}
	client := ent.NewClient(ent.Driver(measuredDriver{entsql.OpenDB(dialect.Postgres, db)}))
	registerLinkHooks(client)
	rdb := newRedisClient(c.Redis)
	// Session locks must not consume the business pool. Otherwise independent
	// lock owners can occupy every slot and all wait on their own transactions.
	lockDB := stdlib.OpenDB(*pc)
	c.Postgres.LockPool.apply(lockDB)
	kv := newRedisKV(rdb, prefix)
	s := &Store{Driver: DriverPostgres, DB: db, Ent: client, KV: kv, Transient: kv, Lock: newPGLocker(lockDB, prefix), closer: func() error { return errors.Join(lockDB.Close(), rdb.Close(), db.Close()) }, schema: schema}
	s.redis = rdb
	if err = s.KV.Ping(ping); err != nil {
		s.Close()
		return nil, fmt.Errorf("%w: %w", ErrRedisUnavailable, err)
	}
	s.Tasks = &taskqueue.Queue{Ent: client, Dialect: dialect.Postgres, Lock: s.Lock}
	if err = s.migrate(ctx, ""); err != nil {
		s.Close()
		return nil, err
	}
	s.Notifications, err = newNotifications(context.Background(), rdb, prefix)
	if err != nil {
		s.Close()
		return nil, fmt.Errorf("worker notifications: %w", err)
	}
	return s, nil
}

func newRedisClient(c RedisConfig) *redis.Client {
	opts := &redis.Options{Addr: c.Address, Username: c.Username, Password: c.Password, DialTimeout: 5 * time.Second, ReadTimeout: 3 * time.Second, WriteTimeout: 3 * time.Second}
	opts.PoolSize, opts.MinIdleConns = c.PoolSize, c.MinIdleConns
	if c.DialTimeoutMS > 0 {
		opts.DialTimeout = time.Duration(c.DialTimeoutMS) * time.Millisecond
	}
	if c.ReadTimeoutMS > 0 {
		opts.ReadTimeout = time.Duration(c.ReadTimeoutMS) * time.Millisecond
	}
	if c.WriteTimeoutMS > 0 {
		opts.WriteTimeout = time.Duration(c.WriteTimeoutMS) * time.Millisecond
	}
	if c.PoolTimeoutMS > 0 {
		opts.PoolTimeout = time.Duration(c.PoolTimeoutMS) * time.Millisecond
	}
	if c.TLS {
		opts.TLSConfig = redisTLS()
	}
	return redis.NewClient(opts)
}
