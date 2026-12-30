package app

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"go.uber.org/zap"

	"github.com/0xmhha/indexer-go/internal/config"
	"github.com/0xmhha/indexer-go/internal/notifications"
)

// The history cleanup deletes while it reads the store, over more records
// than one batch of a PostgreSQL scan.
func TestNotificationHistoryCleanup(t *testing.T) {
	ctx := context.Background()
	cfg := config.NewConfig()
	setTestDatabase(t, cfg, t.TempDir())
	cfg.SetDefaults()
	store, err := openStore(ctx, &cfg.Database, false, nil, zap.NewNop())
	require.NoError(t, err)
	defer func() { require.NoError(t, store.Close()) }()
	history := notifications.NewPebbleStorage(store.(notifications.KeyValueStore))

	const records = 700
	now := time.Now()
	for i := 0; i < records; i++ {
		at := now.Add(-48 * time.Hour)
		if i%7 == 0 {
			at = now
		}
		require.NoError(t, history.SaveDeliveryHistory(ctx, &notifications.DeliveryHistory{
			NotificationID: fmt.Sprintf("n%04d", i), Attempt: 1, Timestamp: at,
		}))
	}

	count, err := history.CleanupOldHistory(ctx, now.Add(-24*time.Hour))
	require.NoError(t, err)
	require.EqualValues(t, records-100, count)
	for i := 0; i < records; i++ {
		left, err := history.GetDeliveryHistory(ctx, fmt.Sprintf("n%04d", i))
		require.NoError(t, err)
		require.Equal(t, i%7 == 0, len(left) == 1, i)
	}
}
