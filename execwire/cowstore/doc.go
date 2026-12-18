// Package cowstore holds the file-system helpers shared by the offline
// native-store maintenance packages (x/arc/nativestore and
// x/stablenet/executor/nodestore): sealed JSON artifacts, owner-checked file
// and directory identity, tree copy/remove/sync and free-space measurement.
//
// Every helper reports an unsafe or unsupported input with the Unsafe error of
// the Files value it is called on, so each store keeps its own sentinel and
// error text.
package cowstore
