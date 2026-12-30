package receipts

import (
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/0xmhha/indexer-go/pkg/declared"
	"github.com/0xmhha/indexer-go/pkg/feature"
	"github.com/0xmhha/indexer-go/pkg/features/records"
)

type registrar struct {
	feature.Registrar
	deps feature.Deps
}

func (r registrar) Deps() feature.Deps { return r.deps }

// TestTotalsRefusesVersion2: the lookup reads version 1 records only.
func TestTotalsRefusesVersion2(t *testing.T) {
	err := totals{}.Register(registrar{deps: feature.Deps{Settings: func(_ string, into any) error {
		spec := into.(*records.Spec)
		spec.V2 = true
		spec.Sources = []declared.Source{{Name: "s", Address: "0x00000000000000000000000000000000000000aa",
			Events: []string{"PaymentSettled(address indexed merchant, bytes32 indexed orderId, uint256 amount)"}}}
		spec.Tables = []declared.Table{{Name: Table, Source: "s", Event: "PaymentSettled", Keys: [][]string{{"merchant", "orderId"}}}}
		return nil
	}}})
	assert.ErrorContains(t, err, "version 1")
}
