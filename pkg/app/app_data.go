package app

import (
	"fmt"
	"os"

	"github.com/0xmhha/indexer-go/pkg/storage"
	"go.uber.org/zap"
)

// clearDataFolder removes the data folder and all its contents
func clearDataFolder(path string, log *zap.Logger) error {
	info, err := os.Stat(path)
	if err != nil {
		if os.IsNotExist(err) {
			log.Info("Data folder does not exist, nothing to clear", zap.String("path", path))
			return nil
		}
		return fmt.Errorf("failed to stat data folder: %w", err)
	}

	if !info.IsDir() {
		return fmt.Errorf("data path is not a directory: %s", path)
	}

	log.Warn("Clearing data folder", zap.String("path", path))

	if err := os.RemoveAll(path); err != nil {
		return fmt.Errorf("failed to remove data folder: %w", err)
	}

	log.Info("Data folder cleared successfully", zap.String("path", path))
	return nil
}

// reindexData clears blockchain data while preserving verification data (ABIs, source code, verification status)
func reindexData(path string, log *zap.Logger) error {
	info, err := os.Stat(path)
	if err != nil {
		if os.IsNotExist(err) {
			log.Info("Data folder does not exist, nothing to reindex", zap.String("path", path))
			return nil
		}
		return fmt.Errorf("failed to stat data folder: %w", err)
	}

	if !info.IsDir() {
		return fmt.Errorf("data path is not a directory: %s", path)
	}

	log.Warn("Reindexing: clearing blockchain data while preserving verification data", zap.String("path", path))

	// Open Pebble database
	storageConfig := storage.DefaultConfig(path)
	storageConfig.ReadOnly = false
	db, err := storage.NewPebbleStorage(storageConfig)
	if err != nil {
		return fmt.Errorf("failed to open database: %w", err)
	}
	defer func() {
		if err := db.Close(); err != nil {
			log.Error("Failed to close database after reindex", zap.Error(err))
		}
	}()

	// Every prefix storing chain data is deleted; user data (contract
	// verification) is preserved. Packages register their prefixes
	// (storage.RegisterKeyspace), so new data cannot be missed here.
	preservePrefixes := storage.PrefixesOf(storage.Preserved)
	deletePrefixes := storage.PrefixesOf(storage.ChainData)

	var deletedCount int64
	var preservedCount int64

	// Delete data with specified prefixes
	for _, prefix := range deletePrefixes {
		count, err := db.DeleteByPrefix([]byte(prefix))
		if err != nil {
			log.Warn("Failed to delete prefix", zap.String("prefix", prefix), zap.Error(err))
			continue
		}
		if count > 0 {
			log.Debug("Deleted keys with prefix", zap.String("prefix", prefix), zap.Int64("count", count))
			deletedCount += count
		}
	}

	// Log preserved prefixes info
	for _, prefix := range preservePrefixes {
		count, err := db.CountByPrefix([]byte(prefix))
		if err != nil {
			log.Warn("Failed to count preserved prefix", zap.String("prefix", prefix), zap.Error(err))
			continue
		}
		if count > 0 {
			log.Info("Preserved keys with prefix", zap.String("prefix", prefix), zap.Int64("count", count))
			preservedCount += count
		}
	}

	log.Info("Reindex completed",
		zap.Int64("deleted_keys", deletedCount),
		zap.Int64("preserved_keys", preservedCount),
		zap.String("path", path),
	)

	return nil
}
