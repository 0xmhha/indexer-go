// Package arc implements Arc's USDC-native execution accounting.
package arc

import (
	"github.com/ethereum/go-ethereum/common"

	"github.com/0xmhha/indexer-go/pkg/chains"
	"github.com/0xmhha/indexer-go/pkg/chains/evm"
)

const ID = "arc"

var NativeEmitter = common.HexToAddress("0xfffffffffffffffffffffffffffffffffffffffe")

// USDCToken is the ERC-20 interface of native USDC, at the same address on
// every Arc chain. It shows the account's native balance at 6 decimals.
var USDCToken = common.HexToAddress("0x3600000000000000000000000000000000000000")

// KnownTokens returns the token metadata Arc defines
// (chains.KnownTokenProfile). Name and symbol come from the contract.
func KnownTokens(uint64) map[common.Address]chains.KnownToken {
	return map[common.Address]chains.KnownToken{USDCToken: {Decimals: 6, NativeView: true}}
}

func New() *evm.Profile {
	return evm.New(ID,
		evm.WithExecutionJournals(true),
		evm.WithBlobCapability(BlobCapability()),
		evm.WithDetect(func(info chains.NodeInfo) bool { return info.ChainID == 5042 || info.ChainID == 5042002 }),
		evm.WithNativeAccounting(Accounting{}),
		evm.WithNativeCoinContract(NativeEmitter),
		evm.WithKnownTokens(KnownTokens),
		evm.WithUnknownTxTypesRefused(),
	)
}

func init() { chains.Register(New(), 100) }
