package port

import (
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// A record stored before the grade and the EVM version were kept reads with
// both empty, and the APIs report its grade as unknown.
func TestContractVerificationWithoutGrade(t *testing.T) {
	var old ContractVerification
	require.NoError(t, json.Unmarshal([]byte(`{"Name":"Token","IsVerified":true}`), &old))

	assert.Empty(t, old.MatchGrade)
	assert.Empty(t, old.EVMVersion)
	assert.Equal(t, "unknown", old.MatchGrade.APIValue())
	for _, grade := range []MatchGrade{MatchGradeExact, MatchGradePartial, MatchGradeSystem} {
		assert.Equal(t, string(grade), grade.APIValue())
	}
}
