package chains_test

import "testing"

// TestChainWordMatching: chain names count only as whole words of an
// identifier or string, so "arc" does not match "search" or "archive".
func TestChainWordMatching(t *testing.T) {
	cases := []struct {
		name string
		want bool
	}{
		{"Arc", true},
		{"arc", true},
		{"ArcConfig", true},
		{"newArcProfile", true},
		{"ARC", true},
		{"arc_native", true},
		{"x/arc/ingress", true},
		{"wemix", true},
		{"WemixHeader", true},
		{"beacon", true},
		{"BeaconRoot", true},
		{"BeaconSlot", true},
		{"beaconBlock", true},
		// The EIP-4788 names are Ethereum's, not a chain's.
		{"parent_beacon_block_root", false},
		{"parentBeaconBlockRoot", false},
		{"ParentBeaconRoot", false},
		{"ParentBeaconBlockRoot", false},
		{"BEACON_ROOTS_ADDRESS", false},
		{"BeaconRoots", false},
		{"search", false},
		{"Archive", false},
		{"march", false},
		{"Parc", false},
		{"arcade", false},
		{"Beaconing", false},
		{"wemixer", false},
		{"", false},
		// Names that matched before keep matching.
		{"WBFT", true},
		{"stablenet", true},
		{"GasTipCap", false},
	}
	for _, c := range cases {
		if got := isChainSpecific(c.name); got != c.want {
			t.Errorf("isChainSpecific(%q) = %v, want %v", c.name, got, c.want)
		}
	}
}
