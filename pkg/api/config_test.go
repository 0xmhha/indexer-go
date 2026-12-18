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
