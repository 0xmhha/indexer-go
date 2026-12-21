package systemcontracts

import (
	"testing"
)

func TestSystemContractAddresses(t *testing.T) {
	// Verify the map contains expected addresses
	if len(SystemContractAddresses) == 0 {
		t.Error("SystemContractAddresses map should not be empty")
	}

	// Check that NativeCoinAdapter is in the map
	if !SystemContractAddresses[NativeCoinAdapterAddress] {
		t.Error("NativeCoinAdapterAddress should be in SystemContractAddresses map")
	}

	// Check GovValidator is in the map
	if !SystemContractAddresses[GovValidatorAddress] {
		t.Error("GovValidatorAddress should be in SystemContractAddresses map")
	}
}

func TestEventSignatureToName(t *testing.T) {
	// Verify the map is populated
	if len(EventSignatureToName) == 0 {
		t.Error("EventSignatureToName map should not be empty")
	}

	// Check specific mappings
	if name, ok := EventSignatureToName[EventSigTransfer]; !ok {
		t.Error("EventSigTransfer should be in EventSignatureToName")
	} else if name == "" {
		t.Error("EventSigTransfer name should not be empty")
	}
}
