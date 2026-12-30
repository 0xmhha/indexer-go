package tools

import (
	"context"
	"encoding/json"

	"github.com/0xmhha/indexer-go/pkg/mcp"
)

// tool is a tool of this package: a spec and the function it runs.
type tool struct {
	spec mcp.ToolSpec
	run  func(context.Context, json.RawMessage) (any, error)
}

func (t tool) Spec() mcp.ToolSpec { return t.spec }

// Call implements mcp.Tool. Who may call is decided before: every principal
// reads the same.
func (t tool) Call(ctx context.Context, _ mcp.Principal, arguments json.RawMessage) (any, error) {
	return t.run(ctx, arguments)
}
