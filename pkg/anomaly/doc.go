// Package anomaly defines what an on-chain anomaly detector reads and
// reports.
//
// A Detector reads one block as a BlockAnalysisView and returns Findings. A
// Registry holds the detectors of one chain and runs them over one block at a
// time. A detector that keeps state over blocks is a Rewinder, so that a
// reorganization can take blocks back. The built-in detectors are in package
// rules, and package baseline has the fixed-point statistics.
//
// The results are deterministic: the same blocks in the same order give the
// same findings, byte for byte. Detectors read no clock, randomness, network
// or database, use no floating point, and give lists in a sorted or block
// order rather than a map's. Package anomalytest checks this.
//
// The package imports no chain profile, storage implementation or node
// client. Detectors that are specific to a chain belong under x/<chain> and
// are given to the Registry by whoever builds it.
package anomaly
