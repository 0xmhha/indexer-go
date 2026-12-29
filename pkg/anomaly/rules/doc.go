// Package rules has the built-in anomaly detectors.
//
// All but TransferSurge judge one block by itself and keep nothing between
// blocks, so a reorganization needs no undo for them. TransferSurge compares a
// block with the blocks before it and is an anomaly.Rewinder. DeepReorg,
// FailedTransactions, LowParticipation and RoundChange report on the block as
// a whole.
//
// The detectors that read logs take only successful transactions, check the number of topics
// and the data length of a log before reading it, and skip a log that does
// not have the expected shape. Any contract can emit any event, so a finding
// says what a contract logged, not that it happened: nothing checks it
// against the contract's state.
//
// A finding names accounts, numbers and log positions only; no text from the
// chain enters it. It lists at most MaxEvidence logs and counts the others in
// OmittedEvidence; each detector says which logs it keeps. The logs of a block
// are all read, so time and memory grow with the size of the block.
//
// The settings of a detector are not part of a finding's ID: the same block
// judged with other settings gives the same ID, possibly with another severity
// or score. Whoever stores findings by ID has to decide what a change of
// settings does.
//
// The events are the common ERC and EIP-1967 ones. Contracts that a chain
// defines itself are not named here: their events and addresses are given as
// settings.
//
// # Flash loans
//
// There is no flash loan detector. Some lenders log their flash loans
// (FlashLoan of Aave V3, Flash of Uniswap V3), others do not: a flash swap of
// Uniswap V2 logs only Swap and Sync. Taking one is ordinary: arbitrage,
// liquidations and collateral swaps use them. An attack differs in what other
// accounts or pools lose. Sync logs the reserves of a V2 pool after a change,
// but the logs do not give this for pools in general, nor which contracts are
// pools. A detector needs the set of pools and lenders and the reserves or
// balances before and after the transaction.
package rules
