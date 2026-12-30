package graphql

import (
	"context"
	"encoding/json"
	"html/template"
	"net/http"
	"time"

	abiDecoder "github.com/0xmhha/indexer-go/internal/abi"
	apimiddleware "github.com/0xmhha/indexer-go/internal/api/middleware"
	"github.com/0xmhha/indexer-go/internal/constants"
	"github.com/0xmhha/indexer-go/internal/notifications"
	"github.com/0xmhha/indexer-go/internal/rpcproxy"
	"github.com/0xmhha/indexer-go/internal/verification"
	"github.com/0xmhha/indexer-go/pkg/core/port"
	"github.com/0xmhha/indexer-go/pkg/events"
	"github.com/0xmhha/indexer-go/pkg/feature"
	"github.com/0xmhha/indexer-go/pkg/stream"
	"github.com/graphql-go/graphql"
	"github.com/graphql-go/graphql/gqlerrors"
	"github.com/graphql-go/graphql/language/parser"
	"github.com/graphql-go/graphql/language/source"
	"go.uber.org/zap"
)

// Handler handles GraphQL requests
type Handler struct {
	schema *Schema
	logger *zap.Logger
	limits Limits
	// statistics is the gate of the statistic queries; nil for no limit.
	statistics *apimiddleware.StatisticGate
}

// HandlerOptions contains optional configuration for the GraphQL handler
type HandlerOptions struct {
	RPCProxy                    *rpcproxy.Proxy
	NotificationService         notifications.Service
	ContractRegistrationService *events.ContractRegistrationService
	// Stream is the outbox of the change stream, for the streamSequence
	// query; nil when events are not kept.
	Stream stream.Outbox
	// Verification serves the verifyContract mutation; nil answers that no
	// verifier is configured.
	Verification *verification.Service
	// VerificationTimeout bounds the verifyContract fields of one request
	// together; zero means verification.SyncTimeout(0).
	VerificationTimeout time.Duration
	// Limits bound the depth and complexity of requests.
	Limits Limits
	// ExtensionsOnly builds the schema from the extensions alone, without
	// the explorer's modules: the indexer keeps only declared data
	// (indexer.mode: declared, refactoring plan R6-1).
	ExtensionsOnly bool
	// ABIDecoder is shared with the other handlers of the same store, so that
	// an ABI set or removed through them takes effect here. Whoever made it
	// has loaded the stored ABIs. Nil gives the handler a decoder of its own.
	ABIDecoder *abiDecoder.Decoder
	// Statistics bounds how many queries that select a statistic field run
	// at once; it is shared with the other handlers of the same store. Nil
	// means no limit.
	Statistics *apimiddleware.StatisticGate
	// Services returns the chain's running feature service of a name, nil
	// when there is none, for the extensions that serve one.
	Services func(name string) feature.Service
}

// NewHandler creates a new GraphQL handler
func NewHandler(store port.QueryStore, logger *zap.Logger) (*Handler, error) {
	return NewHandlerWithOptions(store, logger, nil)
}

// NewHandlerWithOptions creates a new GraphQL handler with optional configurations
func NewHandlerWithOptions(store port.QueryStore, logger *zap.Logger, opts *HandlerOptions) (*Handler, error) {
	builder := NewSchemaBuilder(store, logger)
	if opts != nil {
		builder.schema.abiDecoder = opts.ABIDecoder
		builder.schema.stream = opts.Stream
		builder.schema.verification = opts.Verification
		builder.schema.verificationTimeout = opts.VerificationTimeout
		builder.schema.services = opts.Services
	}
	if opts == nil || !opts.ExtensionsOnly {
		builder = builder.WithModules(opts)
	}
	if opts != nil && opts.RPCProxy != nil {
		logger.Info("GraphQL RPC Proxy queries enabled")
	}
	if opts != nil && opts.NotificationService != nil {
		logger.Info("GraphQL Notification queries enabled")
	}
	if opts != nil && opts.ContractRegistrationService != nil {
		logger.Info("GraphQL Dynamic Contract queries enabled")
	}

	schema, err := builder.Build()
	if err != nil {
		return nil, err
	}

	handler := &Handler{schema: schema, logger: logger}
	if opts != nil {
		handler.limits = opts.Limits
		handler.statistics = opts.Statistics
	}
	return handler, nil
}

// ABIDecoder returns the decoder the handler decodes logs with, to be shared
// with the other handlers of its store.
func (h *Handler) ABIDecoder() *abiDecoder.Decoder {
	return h.schema.abiDecoder
}

// ServeHTTP implements http.Handler.
func (h *Handler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	h.serveRequest(w, r)
}

// PlaygroundHandler returns a handler for the GraphQL playground of a
// handler served at the default GraphQL path.
func (h *Handler) PlaygroundHandler() http.HandlerFunc {
	return h.PlaygroundHandlerAt(constants.DefaultGraphQLPath)
}

// PlaygroundHandlerAt returns a handler for the GraphQL playground that sends
// its requests to endpoint, the URL path this handler is served at. The page
// takes nothing from the request.
func (h *Handler) PlaygroundHandlerAt(endpoint string) http.HandlerFunc {
	return func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		w.WriteHeader(http.StatusOK)
		if err := playgroundTemplate.Execute(w, endpoint); err != nil {
			h.logger.Debug("failed to write the GraphQL playground", zap.Error(err)) // the client left
		}
	}
}

// playgroundTemplate is the playground page of the GraphQL endpoint it is
// executed with, which html/template quotes and escapes for the script. The
// hashes are of the files in the npm package of that version; change them
// together with it.
var playgroundTemplate = template.Must(template.New("playground").Parse(`
<!DOCTYPE html>
<html>
<head>
  <title>GraphQL Playground</title>
  <meta charset="utf-8">
  <meta name="viewport" content="width=device-width, initial-scale=1">
  <link rel="stylesheet" href="https://cdn.jsdelivr.net/npm/graphql-playground-react@1.7.28/build/static/css/index.css" integrity="sha384-xb+UHILNN4fV3NgQMTjXk0x9A80U0hmkraTFvucUYTILJymGT8E1Aq2278NSi5+3" crossorigin="anonymous" />
  <link rel="shortcut icon" href="https://cdn.jsdelivr.net/npm/graphql-playground-react@1.7.28/build/favicon.png" />
  <script src="https://cdn.jsdelivr.net/npm/graphql-playground-react@1.7.28/build/static/js/middleware.js" integrity="sha384-ardaO17esJ2ZxvY24V1OE6X4j+Z3WKgGMptrlDLmD+2w/JC3nbQ5ZfKGY2zfOPEE" crossorigin="anonymous"></script>
</head>
<body>
  <div id="root"></div>
  <script>
    window.addEventListener('load', function (event) {
      GraphQLPlayground.init(document.getElementById('root'), {
        endpoint: {{ . }},
        settings: {
          'request.credentials': 'same-origin',
        },
      })
    })
  </script>
</body>
</html>
`))

// Validate returns why document does not validate against the served
// schema, nil when it does.
func (h *Handler) Validate(document string) []string {
	doc, err := parser.Parse(parser.ParseParams{Source: source.NewSource(&source.Source{Body: []byte(document)})})
	if err != nil {
		return []string{err.Error()}
	}
	res := graphql.ValidateDocument(&h.schema.schema, doc, nil)
	if res.IsValid {
		return nil
	}
	msgs := make([]string, len(res.Errors))
	for i, e := range res.Errors {
		msgs[i] = e.Message
	}
	return msgs
}

// Execute runs a GraphQL document against the served schema (for fixed
// documents such as the REST API's). Of the request limits only the execution
// time applies.
func (h *Handler) Execute(ctx context.Context, document string, variables map[string]interface{}) *graphql.Result {
	parsed, err := parseDocument(document)
	if err != nil {
		return &graphql.Result{Errors: gqlerrors.FormatErrors(err)}
	}
	schema := h.schema.schema
	validated := validateExecutionDocument(&schema, parsed.ast)
	if !validated.IsValid {
		return parsed.locate(&graphql.Result{Errors: validated.Errors})
	}
	return parsed.locate(h.executeParsed(ctx, schema, parsed.ast, "", variables))
}

// ExecuteQuery executes a GraphQL query for tests using the same read boundary.
func (h *Handler) ExecuteQuery(query string, variables map[string]interface{}) *graphql.Result {
	return h.Execute(context.Background(), query, variables)
}

// ExecuteQueryJSON executes a GraphQL query and returns JSON (for testing)
func (h *Handler) ExecuteQueryJSON(query string, variables map[string]interface{}) ([]byte, error) {
	result := h.ExecuteQuery(query, variables)
	return json.Marshal(result)
}

// QueryStatistics returns every query field of the served schema and whether
// it is a statistic, one whose work grows with a block range or the chain.
func (h *Handler) QueryStatistics() map[string]bool {
	out := map[string]bool{}
	for name := range h.schema.schema.QueryType().Fields() {
		out[name] = h.schema.statistics[name]
	}
	return out
}
