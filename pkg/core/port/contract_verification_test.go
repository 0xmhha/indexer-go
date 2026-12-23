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

// A record without values is written without the field, so its bytes are those
// of a record from before the values were kept. An empty list is written.
func TestContractVerificationImmutablesBytes(t *testing.T) {
	without, err := json.Marshal(ContractVerification{})
	require.NoError(t, err)
	assert.NotContains(t, string(without), "Immutables")

	none, err := json.Marshal(ContractVerification{Immutables: []ImmutableValue{}})
	require.NoError(t, err)
	assert.Contains(t, string(none), `"Immutables":[]`)
}
