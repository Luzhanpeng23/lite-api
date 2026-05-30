package store

import (
	"openai-proxy/internal/config"

	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

// Init 初始化数据库连接并自动迁移
func Init(cfg config.DatabaseConfig) (*gorm.DB, error) {
	var dialector gorm.Dialector

	switch cfg.Driver {
	case "postgres":
		dialector = postgresDialector(cfg.DSN)
	default: // sqlite
		dialector = sqlite.Open(cfg.DSN)
	}

	db, err := gorm.Open(dialector, &gorm.Config{
		Logger: logger.Default.LogMode(logger.Warn),
	})
	if err != nil {
		return nil, err
	}

	// 自动迁移建表
	if err := db.AutoMigrate(&APIKey{}, &Upstream{}, &RequestLog{}); err != nil {
		return nil, err
	}

	return db, nil
}

func postgresDialector(dsn string) gorm.Dialector {
	// 延迟引入 postgres driver，sqlite 模式下不加载
	// 使用方式：dsn 格式 "host=localhost user=xxx password=xxx dbname=xxx port=5432 sslmode=disable"
	// 需要额外安装：gorm.io/driver/postgres
	return nil
}
