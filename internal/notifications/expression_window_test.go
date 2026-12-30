package notifications

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

// The window functions of anomaly rules read stored blocks, which the fast
// path does not have yet: a setting cannot use them.
func TestSettingsRefuseWindowFunctions(t *testing.T) {
	for _, condition := range []string{
		`bigCmp(windowAvg("tx_count", 10), 5) > 0`,
		`zScore("tx_count", 10) > 0`,
		`txCountInWindow(tx.from, 10) > 0`,
	} {
		for _, delivery := range []Delivery{"", DeliveryFast} {
			err := validateExpressions(&NotificationSetting{Condition: condition, Delivery: delivery})
			assert.ErrorContains(t, err, "undeclared reference", "%s %q", condition, delivery)
		}
	}
}
