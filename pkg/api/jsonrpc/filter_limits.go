package jsonrpc

import (
	"fmt"

	"github.com/0xmhha/indexer-go/pkg/core/port"
)

// Size caps of one log filter, the same as go-ethereum's eth/filters
// (maxTopics, maxSubTopics, maxAddresses). Without them a 2 MiB request
// could hold a filter of tens of thousands of addresses, and every client
// may hold many filters.
const (
	maxLogFilterTopics      = 4
	maxLogFilterTopicValues = 1000
	maxLogFilterAddresses   = 1000
)

// validateLogFilterSize refuses a log filter that names more topic
// positions, values in a position or addresses than the caps allow, with
// InvalidParams. eth_newFilter and eth_getLogs both use it.
func validateLogFilterSize(f *port.LogFilter) *Error {
	if len(f.Topics) > maxLogFilterTopics {
		return NewError(InvalidParams, fmt.Sprintf("too many topic positions (max %d)", maxLogFilterTopics), nil)
	}
	for _, values := range f.Topics {
		if len(values) > maxLogFilterTopicValues {
			return NewError(InvalidParams, fmt.Sprintf("too many values in a topic position (max %d)", maxLogFilterTopicValues), nil)
		}
	}
	if len(f.Addresses) > maxLogFilterAddresses {
		return NewError(InvalidParams, fmt.Sprintf("too many addresses (max %d)", maxLogFilterAddresses), nil)
	}
	return nil
}
