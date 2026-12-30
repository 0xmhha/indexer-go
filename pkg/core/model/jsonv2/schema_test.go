package jsonv2_test

import (
	"encoding/json"
	"maps"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"

	"github.com/0xmhha/indexer-go/pkg/api/jsonrpc"
	"github.com/0xmhha/indexer-go/pkg/api/jsonrpc/schematest"
	"github.com/0xmhha/indexer-go/pkg/core/model"
	"github.com/0xmhha/indexer-go/pkg/core/model/jsonv2"
	"github.com/0xmhha/indexer-go/pkg/storage"
)

// publishedDocument is the version 2 OpenRPC document of a server with the
// extensions this test links.
func publishedDocument(t *testing.T) []byte {
	t.Helper()
	st, err := storage.NewPebbleStorage(storage.DefaultConfig(t.TempDir()))
	require.NoError(t, err)
	t.Cleanup(func() { _ = st.Close() })
	srv := jsonrpc.NewServer(st, zap.NewNop())
	t.Cleanup(srv.Close)
	answer := httptest.NewRecorder()
	srv.V2().ServeOpenRPC(answer, httptest.NewRequest(http.MethodGet, "/openrpc.json", nil))
	return answer.Body.Bytes()
}

// goldenShape is the published shape of a golden file.
func goldenShape(name string) string {
	switch {
	case strings.Contains(name, "receipt"):
		return "Receipt"
	case strings.HasSuffix(name, ".tx.json"):
		return "Transaction"
	case strings.HasPrefix(name, "log"):
		return "Log"
	}
	return "Block"
}

// TestGoldenAnswersMatchTheirSchemas: what the encoder writes, every
// transaction type and the members chains add included, matches the published
// shapes and holds nothing they leave out.
func TestGoldenAnswersMatchTheirSchemas(t *testing.T) {
	document, err := schematest.Load(publishedDocument(t))
	require.NoError(t, err)
	files, err := filepath.Glob(filepath.Join("testdata", "golden", "*.json"))
	require.NoError(t, err)
	require.Greater(t, len(files), 15)
	for _, file := range files {
		raw, err := os.ReadFile(file)
		require.NoError(t, err)
		name := filepath.Base(file)
		assert.Empty(t, document.CheckShape(goldenShape(name), raw), name)
	}
}

// TestShapesRequireWhatIsAlwaysWritten: an empty value has exactly the
// members its shape requires.
func TestShapesRequireWhatIsAlwaysWritten(t *testing.T) {
	var published struct {
		Components struct {
			Schemas map[string]struct {
				Required []string `json:"required"`
			} `json:"schemas"`
		} `json:"components"`
	}
	raw := publishedDocument(t)
	require.NoError(t, json.Unmarshal(raw, &published))
	document, err := schematest.Load(raw)
	require.NoError(t, err)

	block, err := jsonv2.Block(&model.Block{}, jsonv2.BlockOptions{})
	require.NoError(t, err)
	// Unmined, so that the members of a block are null and not left out.
	tx, err := jsonv2.Transaction(&model.Transaction{}, nil, nil)
	require.NoError(t, err)
	receipt, err := jsonv2.Receipt(&model.Receipt{}, &model.Transaction{})
	require.NoError(t, err)
	log, err := jsonv2.Log(&model.Log{})
	require.NoError(t, err)

	for shape, value := range map[string]json.RawMessage{
		"Block": block, "Transaction": tx, "Receipt": receipt, "Log": log,
	} {
		assert.Empty(t, document.CheckShape(shape, value), shape)
		written := keys(t, value)
		if shape == "Receipt" {
			delete(written, "status") // written today, not promised
		}
		assert.ElementsMatch(t, published.Components.Schemas[shape].Required, slices.Collect(maps.Keys(written)), shape)
	}
}
