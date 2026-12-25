package sqldb_locks

// T4 回归测试：本包此前用 `sqldb_storage.NewStorageBySqlDb(db, cm)` 建 Storage，
// 没有传递任何 StorageOptions，调用方无法注入时间源（只能吃数据库服务端时钟）。
// 这里用真实 sqlite3 文件库（不是 :memory:，避免连接池多连接各自建库的干扰），
// 证明：默认不注入（GetTime 走数据库时间）、SetDefaultTimeProvider 能透传、
// 显式 WithStorageOptions 能覆盖、清缓存后换源生效。

import (
	"context"
	"database/sql"
	"path/filepath"
	"sync"
	"testing"
	"time"

	sqldb_storage "github.com/storage-lock/go-sqldb-storage"
	"github.com/stretchr/testify/assert"
)

type t4FixedProvider struct {
	mu    sync.Mutex
	value time.Time
	calls int
}

func (p *t4FixedProvider) GetTime(ctx context.Context) (time.Time, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.calls++
	return p.value, nil
}

func (p *t4FixedProvider) count() int {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.calls
}

// t4DB 建一个真实 sqlite3 文件库（单连接，避免 :memory: 每连接一个库的问题）。
func t4DB(t *testing.T) *sql.DB {
	t.Helper()
	db, err := sql.Open("sqlite3", filepath.Join(t.TempDir(), "t4.db"))
	assert.NoError(t, err)
	db.SetMaxOpenConns(1)
	t.Cleanup(func() {
		_ = ShutdownAllFactories(context.Background())
		_ = db.Close()
	})
	return db
}

func TestT4_TimeProvider_DefaultIsNil(t *testing.T) {
	orig := currentTimeProvider()
	defer SetDefaultTimeProvider(orig)

	assert.Nil(t, currentTimeProvider(), "默认不注入：用数据库服务端时间")

	custom := &t4FixedProvider{value: time.Unix(1790000000, 0)}
	SetDefaultTimeProvider(custom)
	assert.Equal(t, custom, currentTimeProvider())

	SetDefaultTimeProvider(nil)
	assert.Nil(t, currentTimeProvider())
}

func TestT4_TimeProvider_ConcurrentSwapIsRaceFree(t *testing.T) {
	orig := currentTimeProvider()
	defer SetDefaultTimeProvider(orig)

	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(2)
		go func() {
			defer wg.Done()
			_ = currentTimeProvider()
		}()
		go func(seed int) {
			defer wg.Done()
			SetDefaultTimeProvider(&t4FixedProvider{value: time.Unix(int64(seed), 0)})
		}(i)
	}
	wg.Wait()
	SetDefaultTimeProvider(orig)
}

func TestT4_TimeProvider_PassthroughToStorageOptions(t *testing.T) {
	orig := currentTimeProvider()
	defer SetDefaultTimeProvider(orig)
	ctx := context.Background()

	// 1) 默认：GetTime 走数据库时间，注入源不被调用
	_ = ShutdownAllFactories(ctx)
	db1 := t4DB(t)
	SetDefaultTimeProvider(nil)
	factory, err := GetLockFactoryBySqlDb(ctx, db1)
	assert.NoError(t, err)
	assert.NotNil(t, factory)
	dbTime, err := factory.Storage.GetTime(ctx)
	assert.NoError(t, err)
	assert.False(t, dbTime.IsZero())

	// 2) 显式默认源：GetTime 直接来自注入源
	_ = ShutdownAllFactories(ctx)
	injected := &t4FixedProvider{value: time.Date(2026, 12, 25, 10, 20, 30, 0, time.UTC)}
	SetDefaultTimeProvider(injected)
	db2 := t4DB(t)
	factory, err = GetLockFactoryBySqlDb(ctx, db2)
	assert.NoError(t, err)
	got, err := factory.Storage.GetTime(ctx)
	assert.NoError(t, err)
	assert.True(t, injected.value.Equal(got), "默认时间源必须透传到 Storage 的 GetTime")
	assert.Equal(t, 1, injected.count())

	// 3) WithStorageOptions 显式覆盖（优先于包级默认）
	_ = ShutdownAllFactories(ctx)
	explicit := &t4FixedProvider{value: time.Date(2026, 12, 25, 11, 0, 0, 0, time.UTC)}
	db3 := t4DB(t)
	factory, err = GetLockFactoryBySqlDbWithStorageOptions(ctx, db3, sqldb_storage.NewSqlDbStorageOptions().SetTimeProvider(explicit))
	assert.NoError(t, err)
	got, err = factory.Storage.GetTime(ctx)
	assert.NoError(t, err)
	assert.True(t, explicit.value.Equal(got))
	assert.Equal(t, 1, explicit.count())
}

func TestT4_TimeProvider_CachedFactoryKeepsOldProviderUntilShutdown(t *testing.T) {
	orig := currentTimeProvider()
	defer SetDefaultTimeProvider(orig)
	ctx := context.Background()
	_ = ShutdownAllFactories(ctx)
	db := t4DB(t)

	first := &t4FixedProvider{value: time.Date(2026, 12, 25, 10, 0, 0, 0, time.UTC)}
	SetDefaultTimeProvider(first)
	factory, err := GetLockFactoryBySqlDb(ctx, db)
	assert.NoError(t, err)
	got, err := factory.Storage.GetTime(ctx)
	assert.NoError(t, err)
	assert.True(t, first.value.Equal(got))

	// 只换源、不清缓存：已缓存的工厂仍用旧源
	second := &t4FixedProvider{value: time.Date(2026, 12, 25, 11, 0, 0, 0, time.UTC)}
	SetDefaultTimeProvider(second)
	before := second.count()
	got, err = factory.Storage.GetTime(ctx)
	assert.NoError(t, err)
	assert.True(t, first.value.Equal(got), "缓存工厂仍用旧时间源")
	assert.Equal(t, before, second.count(), "新时间源不应被旧工厂调用")

	// 清缓存重建后新工厂用新源。
	// 注意：本包（以及固定连接管理器语义）的工厂 Shutdown 会 Close 调用方传入的
	// *sql.DB（go-storage FixedSqlDBConnectionManager.Shutdown -> db.Close()），
	// 所以清缓存之后必须换一个新的 *sql.DB 重建，不能复用已被关闭的 db。
	assert.NoError(t, ShutdownAllFactories(ctx))
	db2 := t4DB(t)
	factory2, err := GetLockFactoryBySqlDb(ctx, db2)
	assert.NoError(t, err)
	got, err = factory2.Storage.GetTime(ctx)
	assert.NoError(t, err)
	assert.True(t, second.value.Equal(got))
}

func TestT4_NilDBRejected(t *testing.T) {
	ctx := context.Background()
	_, err := GetLockFactoryBySqlDb(ctx, nil)
	assert.Error(t, err)
	_, err = NewLockBySqlDb(ctx, nil, "x")
	assert.Error(t, err)
	_, err = GetLockFactoryBySqlDbWithStorageOptions(ctx, nil, nil)
	assert.Error(t, err)
}
