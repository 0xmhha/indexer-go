// Package verification verifies contract sources for one chain store. The
// Etherscan API and the GraphQL mutation verifyContract share one Service, so
// that the limits and the rule that a verified contract is never verified
// again hold across both.
package verification
