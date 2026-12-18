package api

import "testing"

func TestConfigValidateAllowsHealthOnlyWithoutAPIs(t *testing.T) {
	config := DefaultConfig()
	config.EnableGraphQL, config.EnableJSONRPC, config.EnableWebSocket, config.EnableREST = false, false, false, false

	if err := config.Validate(); err == nil {
		t.Fatal("no API enabled and not health-only must be refused")
	}
	config.HealthOnly = true
	if err := config.Validate(); err != nil {
		t.Fatalf("health-only without APIs must validate: %v", err)
	}
}

func TestConfigValidateRequiresPositiveFilterCap(t *testing.T) {
	cfg := DefaultConfig()
	if cfg.JSONRPCMaxFiltersPerClient != 64 {
		t.Fatalf("default cap = %d, want 64", cfg.JSONRPCMaxFiltersPerClient)
	}
	if err := cfg.Validate(); err != nil {
		t.Fatalf("default config: %v", err)
	}
	for _, n := range []int{0, -1} {
		cfg.JSONRPCMaxFiltersPerClient = n
		if err := cfg.Validate(); err == nil {
			t.Errorf("cap %d was accepted", n)
		}
	}
}
