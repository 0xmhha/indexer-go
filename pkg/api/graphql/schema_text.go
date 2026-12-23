package graphql

import "github.com/0xmhha/indexer-go/internal/api/schematext"

// SchemaText returns the served schema as normalized text: one sorted line
// for each type, field, argument, input field and enum value. It reads no
// data and takes no storage snapshot.
func (h *Handler) SchemaText() (string, error) {
	return schematext.Of(h.schema.schema)
}
