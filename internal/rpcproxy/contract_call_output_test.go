package rpcproxy

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestContractCallAnswersTheRawDataOfAnUnfitOutputType: when the data does
// not hold what the supplied ABI asks for, the raw data is answered.
func TestContractCallAnswersTheRawDataOfAnUnfitOutputType(t *testing.T) {
	for _, output := range []string{"uint256[576460752303423488]", "uint256[]", "string"} {
		p := newTestProxy(t, &fakeNode{}, nil)
		resp, err := p.ContractCall(context.Background(), &ContractCallRequest{
			ContractAddress: account,
			MethodName:      "get",
			Params:          json.RawMessage(`[]`),
			ABI:             `[{"type":"function","name":"get","inputs":[],"outputs":[{"name":"","type":"` + output + `"}],"stateMutability":"view"}]`,
		})
		require.NoError(t, err, output)
		assert.False(t, resp.Decoded, output)
		assert.Nil(t, resp.Result, output)
		assert.Equal(t, "0x01", resp.RawResult, output)
	}
}
