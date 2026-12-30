package token_test

import (
	"math/big"
	"testing"

	"github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/core/types"

	"github.com/0xmhha/indexer-go/internal/features/token"
	"github.com/0xmhha/indexer-go/pkg/core/port"
	"github.com/0xmhha/indexer-go/pkg/feature/featuretest"
	"github.com/0xmhha/indexer-go/pkg/testchain"
)

// TestHoldersAreDeterministic: holder balances, counts and transfer counts
// are the same from genesis, after a restart, by a late backfill and across a
// reorganization.
func TestHoldersAreDeterministic(t *testing.T) {
	from := testchain.NewAccount(1)
	chain := testchain.NewChain(testchain.DefaultChainID,
		map[common.Address]*big.Int{from.Address: new(big.Int).Lsh(big.NewInt(1), 80)})
	contract := common.HexToAddress("0x7001")
	accounts := []common.Address{{}, common.HexToAddress("0xa1"), common.HexToAddress("0xb2"), common.HexToAddress("0xc3")}
	// Every block mints and moves amounts that empty, refill and overdraw
	// the accounts; shift gives another branch other transfers.
	addBlocks := func(c *testchain.Chain, first, count, shift int) {
		for block := first; block < first+count; block++ {
			var specs []testchain.TxSpec
			for i := range 4 {
				sender, recipient := accounts[(block+i+shift)%4], accounts[(block+2*i+1)%4]
				specs = append(specs, testchain.TxSpec{From: from, GasUsed: 60000,
					Tx: &types.LegacyTx{To: &contract, Gas: 100000, GasPrice: big.NewInt(2_000_000_000)},
					Logs: []*types.Log{{Address: contract, Data: common.BigToHash(big.NewInt(int64(block*i%5) * 10)).Bytes(), Topics: []common.Hash{
						common.HexToHash(port.ERC20TransferTopic), common.BytesToHash(sender.Bytes()), common.BytesToHash(recipient.Bytes())}}},
				})
			}
			c.AddBlock(specs...)
		}
	}
	addBlocks(chain, 0, 12, 0)
	featuretest.RequireNoForbiddenUses(t, ".")
	featuretest.RequireDeterministic(t, featuretest.Check{
		Chain:    chain,
		Features: []string{token.HoldersName},
		Requires: []string{token.TransfersName},
		Prefixes: []string{"/data/token/holder/", "/data/token/holderstats/", "/index/token/holder/"},
		Reorg:    func(c *testchain.Chain) { c.Reorg(10); addBlocks(c, 10, 3, 1) },
	})
}
