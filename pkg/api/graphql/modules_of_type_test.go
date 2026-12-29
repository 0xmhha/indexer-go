package graphql

import (
	"context"
	"strconv"
	"strings"
	"testing"

	"github.com/ethereum/go-ethereum/common"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/0xmhha/indexer-go/pkg/core/port"
)

// endlessModules is an account with no end of executors, after the given
// number of validators.
type endlessModules struct {
	port.ModuleIndexReader
	validators int
	read       int // records returned
}

func (m *endlessModules) GetModulesByAccount(_ context.Context, _ common.Address, page port.Page) ([]*port.InstalledModule, string, error) {
	at, _ := strconv.Atoi(page.After)
	records := make([]*port.InstalledModule, page.Limit)
	for i := range records {
		records[i] = &port.InstalledModule{ModuleType: port.ModuleTypeExecutor, InstalledAt: uint64(at + i)}
		if at+i < m.validators {
			records[i].ModuleType = port.ModuleTypeValidator
		}
	}
	m.read += len(records)
	return records, strconv.Itoa(at + len(records)), nil
}

// TestAccountModulesOfTypeReadsBounded: a request reads at most
// moduleScanLimit modules beyond the offset, then answers what it found with
// the cursor to go on from.
func TestAccountModulesOfTypeReadsBounded(t *testing.T) {
	for _, c := range []struct {
		name       string
		validators int
		page       port.Page
		want       int
		next       string
		read       int
	}{
		{"none found", 0, port.Page{Limit: 10}, 0, "10000", moduleScanLimit},
		{"short page", 3, port.Page{Limit: 10}, 3, "10000", moduleScanLimit},
		{"full page, no further match found", 10, port.Page{Limit: 10}, 10, "10", moduleScanLimit + 10},
		{"the offset adds to the limit", 0, port.Page{Limit: 10, Offset: 200}, 0, "10200", 10200},
		{"a cursor replaces the offset", 0, port.Page{Limit: 10, Offset: 200, After: "5"}, 0, "10005", moduleScanLimit},
		{"a further match ends the request", 1000, port.Page{Limit: 10}, 10, "10", 110},
	} {
		t.Run(c.name, func(t *testing.T) {
			reader := &endlessModules{validators: c.validators}
			records, next, err := accountModulesOfType(context.Background(), reader, common.Address{}, port.ModuleTypeValidator, c.page)
			require.NoError(t, err)
			assert.Len(t, records, c.want)
			assert.Equal(t, c.next, next)
			assert.Equal(t, c.read, reader.read)
		})
	}
}

// listedModules is an account's list, a letter per module (V validator, E
// executor); InstalledAt and the cursor are positions. The list is lists[0]
// for the first read, lists[1] for the second and so on, the last one then on.
type listedModules struct {
	port.ModuleIndexReader
	lists []string
	reads int
}

func (m *listedModules) GetModulesByAccount(_ context.Context, _ common.Address, page port.Page) ([]*port.InstalledModule, string, error) {
	list := m.lists[min(m.reads, len(m.lists)-1)]
	m.reads++
	at, _ := strconv.Atoi(page.After)
	var records []*port.InstalledModule
	for ; at < len(list) && len(records) < page.Limit; at++ {
		kind := port.ModuleTypeExecutor
		if list[at] == 'V' {
			kind = port.ModuleTypeValidator
		}
		records = append(records, &port.InstalledModule{ModuleType: kind, InstalledAt: uint64(at)})
	}
	if at >= len(list) {
		return records, "", nil
	}
	return records, strconv.Itoa(at), nil
}

// TestAccountModulesOfTypePage: the page ends at its last match, with the
// cursor after it, also when the list changes between the reads.
func TestAccountModulesOfTypePage(t *testing.T) {
	// 100 is the length of one read.
	tail := strings.Repeat("E", 100) + "V"
	for _, c := range []struct {
		name  string
		lists []string
		page  port.Page
		want  []uint64
		next  string
	}{
		{"cut at the last match", []string{"VVVEE" + tail}, port.Page{Limit: 2}, []uint64{0, 1}, "2"},
		{"the offset after the second read", []string{"VVVEE" + tail}, port.Page{Limit: 2, Offset: 1}, []uint64{1, 2}, "3"},
		{"the list ends with a full page", []string{"VVE"}, port.Page{Limit: 2}, []uint64{0, 1}, ""},
		// The first read's cut is 3 records; then they hold 3 matches.
		{"more matches when read again", []string{"VEVVE" + tail, "VVVVE" + tail}, port.Page{Limit: 2}, []uint64{0, 1}, "2"},
		{"changed again while shortening", []string{"VEEVVE" + tail, "VVVVVE" + tail, "VVVVVE" + tail}, port.Page{Limit: 2}, []uint64{0, 1}, "2"},
		{"fewer matches when read again", []string{"VEVVE" + tail, "EEVVE" + tail}, port.Page{Limit: 2}, []uint64{2}, "3"},
	} {
		t.Run(c.name, func(t *testing.T) {
			records, next, err := accountModulesOfType(context.Background(), &listedModules{lists: c.lists}, common.Address{}, port.ModuleTypeValidator, c.page)
			require.NoError(t, err)
			var got []uint64
			for _, r := range records {
				got = append(got, r.InstalledAt)
			}
			assert.Equal(t, c.want, got)
			assert.Equal(t, c.next, next)
		})
	}
}

// TestAccountModulesOfUnknownType: no module is of an unknown type, so the
// list is empty and nothing is read.
func TestAccountModulesOfUnknownType(t *testing.T) {
	reader := &listedModules{lists: []string{"VVE"}}
	records, next, err := accountModulesOfType(context.Background(), reader, common.Address{}, parseModuleType("unknown"), port.Page{Limit: 10})
	require.NoError(t, err)
	assert.Empty(t, records)
	assert.Empty(t, next)
	assert.Zero(t, reader.reads)
}
