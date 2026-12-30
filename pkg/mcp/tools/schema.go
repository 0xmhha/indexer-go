package tools

import (
	"encoding/json"
	"math"

	"github.com/0xmhha/indexer-go/pkg/mcp"
)

const (
	addressPattern = "^0x[0-9a-fA-F]{40}$"
	hashPattern    = "^0x[0-9a-fA-F]{64}$"
)

func object(properties map[string]*mcp.Schema, required ...string) *mcp.Schema {
	return &mcp.Schema{Type: mcp.TypeObject, Properties: properties, Required: required}
}

func addressSchema(description string) *mcp.Schema {
	return &mcp.Schema{Type: mcp.TypeString, Description: description, MaxLength: 42, Pattern: addressPattern}
}

func hashSchema(description string) *mcp.Schema {
	return &mcp.Schema{Type: mcp.TypeString, Description: description, MaxLength: 66, Pattern: hashPattern}
}

func integerSchema(description string, low, high int64) *mcp.Schema {
	return &mcp.Schema{Type: mcp.TypeInteger, Description: description, Minimum: low, Maximum: high}
}

func blockSchema(description string) *mcp.Schema {
	return integerSchema(description, 0, math.MaxInt64)
}

// decode reads arguments the input schema of a tool has accepted.
func decode[T any](raw json.RawMessage) (T, error) {
	var out T
	if err := json.Unmarshal(raw, &out); err != nil {
		return out, mcp.Invalid("invalid arguments")
	}
	return out, nil
}
