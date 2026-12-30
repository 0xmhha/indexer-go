package mcp

import (
	"context"
	"fmt"
	"testing"

	"github.com/stretchr/testify/require"
)

type refusingPrompt struct{}

func (refusingPrompt) Spec() PromptSpec { return PromptSpec{Name: "refusing"} }

func (refusingPrompt) Get(context.Context, Principal, map[string]string) ([]PromptMessage, error) {
	return nil, fmt.Errorf("%w: tx must be a hash", ErrInvalidArguments)
}

// A prompt refuses argument values as invalid params, with its own words.
func TestPromptRefusesArgumentValues(t *testing.T) {
	s, err := New(Config{Name: "test", Version: "1", Prompts: []Prompt{refusingPrompt{}}})
	require.NoError(t, err)
	body := `{"jsonrpc":"2.0","id":1,"method":"prompts/get","params":{"name":"refusing",` + modernMeta + `}}`
	reply := s.Handle(context.Background(), testPrincipal, ParseMessage([]byte(body)), true)
	require.Contains(t, string(reply.Data), `"code":-32602`)
	require.Contains(t, string(reply.Data), "tx must be a hash")
}
