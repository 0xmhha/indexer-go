package graphql

import (
	"context"
	"errors"
	"fmt"
	"strconv"

	"github.com/0xmhha/indexer-go/internal/constants"
	"github.com/0xmhha/indexer-go/pkg/core/port"
	"github.com/ethereum/go-ethereum/common"
	"github.com/graphql-go/graphql"
	"go.uber.org/zap"
)

// resolveAccountModules resolves all modules for a smart account, grouped by type
func (s *Schema) resolveAccountModules(p graphql.ResolveParams) (interface{}, error) {
	ctx := p.Context

	addressStr, err := argRequired[string](p.Args, "address", "invalid address")
	if err != nil {
		return nil, err
	}

	address := argAddressLenient(addressStr)

	// Cast storage to ModuleIndexReader
	moduleReader, ok := s.storage.(port.ModuleIndexReader)
	if !ok {
		return nil, fmt.Errorf("storage does not support Module queries")
	}

	accountModules, err := moduleReader.GetAccountModules(ctx, address)
	if err != nil {
		return nil, s.resolveFailure("failed to get account modules", err, zap.String("address", addressStr))
	}

	validators := make([]interface{}, len(accountModules.Validators))
	for i, m := range accountModules.Validators {
		validators[i] = s.installedModuleToMap(&m)
	}

	executors := make([]interface{}, len(accountModules.Executors))
	for i, m := range accountModules.Executors {
		executors[i] = s.installedModuleToMap(&m)
	}

	fallbacks := make([]interface{}, len(accountModules.Fallbacks))
	for i, m := range accountModules.Fallbacks {
		fallbacks[i] = s.installedModuleToMap(&m)
	}

	hooks := make([]interface{}, len(accountModules.Hooks))
	for i, m := range accountModules.Hooks {
		hooks[i] = s.installedModuleToMap(&m)
	}

	return map[string]interface{}{
		"account":    addressStr,
		"validators": validators,
		"executors":  executors,
		"fallbacks":  fallbacks,
		"hooks":      hooks,
	}, nil
}

// resolveInstalledModules resolves installed modules with optional filtering by account and type
func (s *Schema) resolveInstalledModules(p graphql.ResolveParams) (interface{}, error) {
	ctx := p.Context

	// Cast storage to ModuleIndexReader
	moduleReader, ok := s.storage.(port.ModuleIndexReader)
	if !ok {
		return nil, fmt.Errorf("storage does not support Module queries")
	}

	pagination := parsePaginationParams(p, constants.DefaultMaxPaginationLimit)

	var records []*port.InstalledModule
	var next string
	var err error

	accountStr, _ := p.Args["account"].(string)
	moduleTypeStr, _ := p.Args["moduleType"].(string)
	if accountStr != "" && moduleTypeStr != "" {
		records, next, err = accountModulesOfType(ctx, moduleReader, argAddressLenient(accountStr), parseModuleType(moduleTypeStr), pagination.page())
	} else if accountStr != "" {
		records, next, err = moduleReader.GetModulesByAccount(ctx, argAddressLenient(accountStr), pagination.page())
	} else if moduleTypeStr != "" {
		// Filter by module type
		moduleType := parseModuleType(moduleTypeStr)
		records, next, err = moduleReader.GetModulesByType(ctx, moduleType, pagination.page())
	} else {
		// Get recently installed modules
		records, next, err = moduleReader.GetRecentModuleEvents(ctx, pagination.page())
	}

	if err != nil {
		if errors.Is(err, port.ErrInvalidCursor) {
			return nil, fmt.Errorf("invalid pagination cursor")
		}
		return nil, s.resolveFailure("failed to get installed modules", err)
	}

	nodes := make([]interface{}, len(records))
	for i, record := range records {
		nodes[i] = s.installedModuleToMap(record)
	}
	return map[string]interface{}{
		"nodes":      nodes,
		"totalCount": len(records),
		"pageInfo":   cursorPageInfo(pagination, next),
	}, nil
}

// moduleScanLimit is how many of an account's modules, beyond the offset,
// one request reads to fill a page of one type.
const moduleScanLimit = 10000

// accountModulesOfType returns one page of the modules of a type installed on
// an account, in the order and with the cursors of the account's list, which
// it reads and filters. The offset counts matching modules. The cursor is
// empty only when no further module matches; a request that reaches
// moduleScanLimit returns what it found and the cursor to go on from, so the
// page can be short. No module is of an unknown type (0): nothing is read.
func accountModulesOfType(ctx context.Context, reader port.ModuleIndexReader, account common.Address, moduleType port.ModuleType, page port.Page) ([]*port.InstalledModule, string, error) {
	if moduleType == 0 {
		return nil, "", nil
	}
	skip := page.Offset
	if page.After != "" {
		skip = 0
	}
	want := skip + page.Limit
	matching := func(records []*port.InstalledModule) (out []*port.InstalledModule) {
		for _, r := range records {
			if r.ModuleType == moduleType {
				out = append(out, r)
			}
		}
		return out
	}

	var matches []*port.InstalledModule
	// The read that held the last match of the page: its cursor, its length up
	// to that match, the matches before it and the cursor after it.
	var cut struct {
		after, next           string
		length, read, matched int
	}
	found := false // the page is full
	cursor := page.After
	for read := 0; ; {
		records, next, err := reader.GetModulesByAccount(ctx, account, port.Page{After: cursor, Limit: constants.DefaultMaxPaginationLimit})
		if err != nil {
			return nil, "", err
		}
		if !found {
			n := len(matches)
			for i, r := range records {
				if r.ModuleType != moduleType {
					continue
				}
				if n++; n == want {
					found = true
					cut.after, cut.next, cut.length, cut.read, cut.matched = cursor, next, i+1, len(records), len(matches)
					break
				}
			}
		}
		matches = append(matches, matching(records)...)
		read += constants.DefaultMaxPaginationLimit
		more := len(matches) > want
		if !more && next != "" && read < skip+moduleScanLimit {
			cursor = next
			continue
		}
		switch {
		case !found: // the list ends, or the read limit, before the page is full
			return matches[min(skip, len(matches)):], next, nil
		case !more && next == "":
			return matches[skip:], "", nil
		}
		// The page ends at its last match: the cursor after it is the cursor
		// of the read that ends there.
		if cut.length == cut.read {
			return matches[skip:want], cut.next, nil
		}
		for length := cut.length; ; {
			last, after, err := reader.GetModulesByAccount(ctx, account, port.Page{After: cut.after, Limit: length})
			if err != nil {
				return nil, "", err
			}
			if got := matching(last); cut.matched+len(got) <= want {
				matches = append(matches[:cut.matched], got...)
				return matches[min(skip, len(matches)):], after, nil
			}
			// The list changed between the reads and now holds too many
			// matches: end the read at the page's last one. Dropping them would
			// put the cursor past them. length shrinks each time.
			for i, n := 0, cut.matched; n < want; i++ {
				if last[i].ModuleType == moduleType {
					n, length = n+1, i+1
				}
			}
		}
	}
}

// resolveModuleStats resolves aggregate statistics for a module contract
func (s *Schema) resolveModuleStats(p graphql.ResolveParams) (interface{}, error) {
	ctx := p.Context

	moduleStr, err := argRequired[string](p.Args, "module", "invalid module address")
	if err != nil {
		return nil, err
	}

	moduleAddr := argAddressLenient(moduleStr)

	// Cast storage to ModuleIndexReader
	moduleReader, ok := s.storage.(port.ModuleIndexReader)
	if !ok {
		return nil, fmt.Errorf("storage does not support Module queries")
	}

	stats, err := moduleReader.GetModuleStats(ctx, moduleAddr)
	if err != nil {
		return nil, s.resolveFailure("failed to get module stats", err, zap.String("module", moduleStr))
	}

	return s.moduleStatsToMap(stats), nil
}

// resolveListModuleStats resolves a paginated list of module stats
func (s *Schema) resolveListModuleStats(p graphql.ResolveParams) (interface{}, error) {
	ctx := p.Context

	// Cast storage to ModuleIndexReader
	moduleReader, ok := s.storage.(port.ModuleIndexReader)
	if !ok {
		return nil, fmt.Errorf("storage does not support Module queries")
	}

	pagination := parsePaginationParams(p, constants.DefaultMaxPaginationLimit)

	statsList, next, err := moduleReader.ListModuleStats(ctx, pagination.page())
	if err != nil {
		if errors.Is(err, port.ErrInvalidCursor) {
			return nil, fmt.Errorf("invalid pagination cursor")
		}
		return nil, s.resolveFailure("failed to list module stats", err)
	}

	nodes := make([]interface{}, len(statsList))
	for i, stats := range statsList {
		nodes[i] = s.moduleStatsToMap(stats)
	}

	return map[string]interface{}{
		"nodes":      nodes,
		"totalCount": len(statsList),
		"pageInfo":   cursorPageInfo(pagination, next),
	}, nil
}

// resolveModuleEventCount resolves the total count of module install records
func (s *Schema) resolveModuleEventCount(p graphql.ResolveParams) (interface{}, error) {
	ctx := p.Context

	// Cast storage to ModuleIndexReader
	moduleReader, ok := s.storage.(port.ModuleIndexReader)
	if !ok {
		return nil, fmt.Errorf("storage does not support Module queries")
	}

	count, err := moduleReader.GetModuleEventCount(ctx)
	if err != nil {
		return nil, s.resolveFailure("failed to get module event count", err)
	}

	return count, nil
}

// installedModuleToMap converts an InstalledModule to a GraphQL-compatible map
func (s *Schema) installedModuleToMap(record *port.InstalledModule) map[string]interface{} {
	result := map[string]interface{}{
		"account":     record.Account.Hex(),
		"module":      record.Module.Hex(),
		"moduleType":  record.ModuleType.String(),
		"installedAt": strconv.FormatUint(record.InstalledAt, 10),
		"installedTx": record.InstalledTx.Hex(),
		"active":      record.Active,
		"timestamp":   strconv.FormatInt(record.Timestamp.Unix(), 10),
	}

	if record.RemovedAt != nil {
		result["removedAt"] = strconv.FormatUint(*record.RemovedAt, 10)
	}

	if record.RemovedTx != nil {
		result["removedTx"] = record.RemovedTx.Hex()
	}

	return result
}

// moduleStatsToMap converts ModuleStats to a GraphQL-compatible map
func (s *Schema) moduleStatsToMap(stats *port.ModuleStats) map[string]interface{} {
	return map[string]interface{}{
		"module":         stats.Module.Hex(),
		"moduleType":     stats.ModuleType.String(),
		"totalInstalls":  strconv.FormatUint(stats.TotalInstalls, 10),
		"activeInstalls": strconv.FormatUint(stats.ActiveInstalls, 10),
	}
}

// parseModuleType converts a string module type to ModuleType
func parseModuleType(s string) port.ModuleType {
	switch s {
	case "VALIDATOR", "validator":
		return port.ModuleTypeValidator
	case "EXECUTOR", "executor":
		return port.ModuleTypeExecutor
	case "FALLBACK", "fallback":
		return port.ModuleTypeFallback
	case "HOOK", "hook":
		return port.ModuleTypeHook
	default:
		return port.ModuleType(0)
	}
}
