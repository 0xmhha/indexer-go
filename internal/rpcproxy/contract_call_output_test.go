package rpcproxy

import (
	"context"
	"encoding/json"
	"strings"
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

// TestContractCallOutputForms: words and bytes are hex, numbers decimal
// strings; inside other values they keep their JSON form.
func TestContractCallOutputForms(t *testing.T) {
	word := func(last string) string { return strings.Repeat("0", 64-len(last)) + last }
	for _, tt := range []struct{ outputs, data, want string }{
		{`{"name":"","type":"uint256"}`, word("ff"), `"255"`},
		{`{"name":"","type":"bytes32"}`, word("01"), `"0x` + word("01") + `"`},
		{`{"name":"","type":"uint8[32]"}`, strings.Repeat(word("02"), 32), `"0x` + strings.Repeat("02", 32) + `"`},
		{`{"name":"","type":"bytes"}`, word("20") + word("1") + "ab" + strings.Repeat("0", 62), `"0xab"`},
		{`{"name":"","type":"uint8[]"}`, word("20") + word("2") + word("1") + word("2"), `"0x0102"`},
		{`{"name":"","type":"address"},{"name":"","type":"bool"}`, word("0") + word("1"), `["0x0000000000000000000000000000000000000000",true]`},
		{`{"name":"","type":"tuple","components":[{"name":"b","type":"uint16"},{"name":"a","type":"uint8[2]"}]}`,
			word("7") + word("1") + word("2"), `{"b":7,"a":[1,2]}`},
	} {
		p := newTestProxy(t, &fakeNode{callResult: "0x" + tt.data}, nil)
		resp, err := p.ContractCall(context.Background(), &ContractCallRequest{
			ContractAddress: account,
			MethodName:      "get",
			Params:          json.RawMessage(`[]`),
			ABI:             `[{"type":"function","name":"get","inputs":[],"outputs":[` + tt.outputs + `]}]`,
		})
		require.NoError(t, err)
		require.True(t, resp.Decoded, tt.outputs)
		got, err := json.Marshal(resp.Result)
		require.NoError(t, err)
		assert.Equal(t, tt.want, string(got), tt.outputs)
	}
}
