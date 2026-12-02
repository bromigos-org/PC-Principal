package backfill

import "testing"

func TestLoadConfigFromEnv_readsEchomancerBackfillSettings(t *testing.T) {
	// Given
	t.Setenv("GNOSIS_TENANT_ID", "tenant-old")
	t.Setenv("DISCORD_HISTORY_BACKFILL_GNOSIS_BATCH_SIZE", "5")
	t.Setenv("ECHOMANCER_TENANT_ID", "tenant-1")
	t.Setenv("DISCORD_HISTORY_BACKFILL_ECHOMANCER_BATCH_SIZE", "17")

	// When
	config := LoadConfigFromEnv()

	// Then
	if config.TenantID != "tenant-1" || config.MemoryBatchSize != 17 {
		t.Fatalf("expected the ECHOMANCER settings to win over the old names, got %#v", config)
	}
}
