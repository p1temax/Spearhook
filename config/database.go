package config

import (
	"fmt"
	"os"
	"path/filepath"

	"gorm.io/driver/postgres"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

var DB *gorm.DB

// InitializeDatabaseFromConfig opens the PostgreSQL control-plane database.
// SQLite remains supported only by the one-time migration tool and tests.
func InitializeDatabaseFromConfig() error {
	dsn := DatabaseDSN()
	if dsn == "" {
		return fmt.Errorf("database.dsn is required (PostgreSQL)")
	}
	if err := os.MkdirAll(filepath.Dir(DatabasePath()), 0755); err != nil {
		return fmt.Errorf("failed to create data directory: %w", err)
	}

	var err error
	DB, err = gorm.Open(postgres.Open(dsn), &gorm.Config{
		Logger: logger.Default.LogMode(logger.Silent),
	})
	if err != nil {
		return fmt.Errorf("failed to connect to PostgreSQL: %w", err)
	}

	sqlDB, err := DB.DB()
	if err != nil {
		return fmt.Errorf("failed to access database pool: %w", err)
	}
	sqlDB.SetMaxOpenConns(DatabaseMaxOpenConns())
	sqlDB.SetMaxIdleConns(DatabaseMaxIdleConns())
	sqlDB.SetConnMaxLifetime(DatabaseConnMaxLifetime())
	return nil
}

// RunMigrations runs database migrations (called from models package to avoid circular dependency)
func RunMigrations() error {
	// This function is called from models package
	// to avoid circular dependency
	return nil
}

// GetDB returns database instance
func GetDB() *gorm.DB {
	return DB
}
