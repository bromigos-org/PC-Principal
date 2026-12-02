package memory

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
)

// clearMemoryEnv unsets every memory setting, under both its ECHOMANCER_*
// name and its old GNOSIS_* name, so a test sees only what it sets itself.
func clearMemoryEnv(t *testing.T) {
	t.Helper()
	for _, name := range []string{
		"ECHOMANCER_ENABLED", "ECHOMANCER_SERVICE_URL", "ECHOMANCER_SERVICE_TOKEN", "ECHOMANCER_TENANT_ID",
		"GNOSIS_ENABLED", "GNOSIS_SERVICE_URL", "GNOSIS_SERVICE_TOKEN", "GNOSIS_TENANT_ID",
	} {
		t.Setenv(name, "")
	}
}

func TestLoadConfigFromEnv_readsEchomancerEnv(t *testing.T) {
	// Given
	clearMemoryEnv(t)
	t.Setenv("ECHOMANCER_ENABLED", "true")
	t.Setenv("ECHOMANCER_SERVICE_URL", "http://echomancer.local")
	t.Setenv("ECHOMANCER_SERVICE_TOKEN", "echomancer-token")
	t.Setenv("ECHOMANCER_TENANT_ID", "tenant-1")

	// When
	config := LoadConfigFromEnv()

	// Then
	if !config.Enabled || config.BaseURL != "http://echomancer.local" || config.Token != "echomancer-token" || config.TenantID != "tenant-1" {
		t.Fatalf("expected ECHOMANCER env config, got %#v", config)
	}
}

func TestLoadConfigFromEnv_oldSettingsAloneStillTurnMemoryOn(t *testing.T) {
	// Given a deployment that still sets only the settings' old names.
	clearMemoryEnv(t)
	writes := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/v1/messages" {
			http.NotFound(w, r)
			return
		}
		if r.Header.Get("Authorization") != "Bearer old-name-token" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		writes++
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"accepted":true}`))
	}))
	t.Cleanup(server.Close)
	t.Setenv("GNOSIS_ENABLED", "true")
	t.Setenv("GNOSIS_SERVICE_URL", server.URL)
	t.Setenv("GNOSIS_SERVICE_TOKEN", "old-name-token")

	// When
	config := LoadConfigFromEnv()
	err := NewClient(config, server.Client()).AddMessage(context.Background(), Message{
		Scope:   testScope(),
		Role:    RoleUser,
		Content: "hello",
	})

	// Then
	if err != nil || writes != 1 {
		t.Fatalf("expected memory on from the old setting names, got err=%v writes=%d config=%#v", err, writes, config)
	}
	if config.TenantID != defaultTenant {
		t.Fatalf("expected the default tenant, got %q", config.TenantID)
	}
}

func TestLoadConfigFromEnv_echomancerNamesWinOverOldNames(t *testing.T) {
	// Given
	clearMemoryEnv(t)
	t.Setenv("ECHOMANCER_ENABLED", "false")
	t.Setenv("ECHOMANCER_SERVICE_URL", "http://echomancer.local")
	t.Setenv("ECHOMANCER_TENANT_ID", "tenant-new")
	t.Setenv("GNOSIS_ENABLED", "true")
	t.Setenv("GNOSIS_SERVICE_URL", "http://old.local")
	t.Setenv("GNOSIS_SERVICE_TOKEN", "old-name-token")
	t.Setenv("GNOSIS_TENANT_ID", "tenant-old")

	// When
	config := LoadConfigFromEnv()

	// Then
	if config.Enabled {
		t.Fatalf("expected ECHOMANCER_ENABLED=false to win over the old name, got %#v", config)
	}
	if config.BaseURL != "http://echomancer.local" || config.TenantID != "tenant-new" {
		t.Fatalf("expected ECHOMANCER names to win, got %#v", config)
	}
	if config.Token != "old-name-token" {
		t.Fatalf("expected an unset ECHOMANCER name to fall back to the old one, got %#v", config)
	}
}
