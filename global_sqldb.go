package sqldb_locks

import (
	"context"
	"database/sql"
	"fmt"

	sqldb_storage "github.com/storage-lock/go-sqldb-storage"
	"github.com/storage-lock/go-storage"
	storage_lock "github.com/storage-lock/go-storage-lock"
	storage_lock_factory "github.com/storage-lock/go-storage-lock-factory"
)

var sqlDbStorageLockFactoryBeanFactory *storage_lock_factory.StorageLockFactoryBeanFactory[*sql.DB, *sql.DB] = storage_lock_factory.NewStorageLockFactoryBeanFactory[*sql.DB, *sql.DB]()

// NewLockBySqlDb 从sql.DB创建锁
func NewLockBySqlDb(ctx context.Context, db *sql.DB, lockId string) (*storage_lock.StorageLock, error) {
	factory, err := GetLockFactoryBySqlDb(ctx, db)
	if err != nil {
		return nil, err
	}
	return factory.CreateLock(lockId)
}

// NewLockBySqlDbWithOptions 从sql.DB创建锁，创建锁的时候可以指定锁的选项
func NewLockBySqlDbWithOptions(ctx context.Context, db *sql.DB, options *storage_lock.StorageLockOptions) (*storage_lock.StorageLock, error) {
	factory, err := GetLockFactoryBySqlDb(ctx, db)
	if err != nil {
		return nil, err
	}
	return factory.CreateLockWithOptions(options)
}

// GetLockFactoryBySqlDb 获取基于 *sql.DB 的锁工厂（单例模式）。
// 会按驱动名自动识别方言；底层 Storage 的时间源取 currentTimeProvider()（默认 nil，
// 即数据库服务端时间）。
func GetLockFactoryBySqlDb(ctx context.Context, db *sql.DB) (*storage_lock_factory.StorageLockFactory[*sql.DB], error) {
	if db == nil {
		return nil, fmt.Errorf("db can not nil")
	}
	return sqlDbStorageLockFactoryBeanFactory.GetOrInit(ctx, db, func(ctx context.Context) (*storage_lock_factory.StorageLockFactory[*sql.DB], error) {
		connectionManager := storage.NewFixedSqlDBConnectionManager(db)
		timeProvider := currentTimeProvider()
		sqlDbStorage, err := sqldb_storage.NewStorageBySqlDbWithOptions(ctx, db, connectionManager, sqldb_storage.NewSqlDbStorageOptions().SetTimeProvider(timeProvider))
		if err != nil {
			return nil, err
		}
		return storage_lock_factory.NewStorageLockFactory[*sql.DB](sqlDbStorage, connectionManager), nil
	})
}

// GetLockFactoryBySqlDbWithStorageOptions 与 GetLockFactoryBySqlDb 相同，
// 可显式指定底层 SqlDbStorageOptions（目前只有 TimeProvider）。
// 显式传入的 options 优先于包级默认时间源；options 为 nil 时等价于 GetLockFactoryBySqlDb。
//
// 注意：工厂按 *sql.DB 单例缓存，第一次初始化后这些参数不再生效；
// 想换时间源请先 ShutdownAllFactories 再重建。
func GetLockFactoryBySqlDbWithStorageOptions(ctx context.Context, db *sql.DB, options *sqldb_storage.SqlDbStorageOptions) (*storage_lock_factory.StorageLockFactory[*sql.DB], error) {
	if db == nil {
		return nil, fmt.Errorf("db can not nil")
	}
	if options == nil {
		return GetLockFactoryBySqlDb(ctx, db)
	}
	return sqlDbStorageLockFactoryBeanFactory.GetOrInit(ctx, db, func(ctx context.Context) (*storage_lock_factory.StorageLockFactory[*sql.DB], error) {
		connectionManager := storage.NewFixedSqlDBConnectionManager(db)
		sqlDbStorage, err := sqldb_storage.NewStorageBySqlDbWithOptions(ctx, db, connectionManager, options)
		if err != nil {
			return nil, err
		}
		return storage_lock_factory.NewStorageLockFactory[*sql.DB](sqlDbStorage, connectionManager), nil
	})
}

// NewLockBySqlDbWithStorageOptions 从 sql.DB + 底层 Storage 选项 + 锁选项创建锁。
func NewLockBySqlDbWithStorageOptions(ctx context.Context, db *sql.DB, lockId string, storageOptions *sqldb_storage.SqlDbStorageOptions, options *storage_lock.StorageLockOptions) (*storage_lock.StorageLock, error) {
	// nil db 直接拒绝：exported 入口被调用方直接传 nil 时应返回错误而不是 panic
	if db == nil {
		return nil, fmt.Errorf("db can not nil")
	}
	factory, err := GetLockFactoryBySqlDbWithStorageOptions(ctx, db, storageOptions)
	if err != nil {
		return nil, err
	}
	if options == nil {
		return factory.CreateLock(lockId)
	}
	return factory.CreateLockWithOptions(options)
}
