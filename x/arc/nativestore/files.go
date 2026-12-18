package nativestore

import (
	"context"

	"github.com/0xmhha/indexer-go/execwire/cowstore"
	"github.com/0xmhha/indexer-go/execwire/retention"
)

type fileIdentity = retention.FileIdentity

// files applies the shared offline file helpers with this package's sentinel.
var files = cowstore.Files{Unsafe: ErrUnsafe}

func sameDir(path string, id fileIdentity) bool  { return files.SameDir(path, id) }
func syncDir(path string) error                  { return cowstore.SyncDir(path) }
func syncTree(path string) error                 { return cowstore.SyncTree(path) }
func readJSON(path string, v any) error          { return files.ReadJSON(path, v) }
func writeJSON(path string, v any) error         { return files.WriteJSON(path, v) }
func removeTree(path string) error               { return files.RemoveTree(path) }
func identity(path string) (fileIdentity, error) { return files.Identity(path) }
func regular(path string) error                  { return files.Regular(path) }
func freeBytes(path string) (uint64, error)      { return files.FreeBytes(path) }
func treeBytes(ctx context.Context, path string) (uint64, error) {
	return files.TreeBytes(ctx, path)
}
func copyTree(ctx context.Context, source, dest string) error {
	return copyTreeWithOwner(ctx, source, dest, false)
}
func copyTreeWithOwner(ctx context.Context, source, dest string, preserveOwner bool) error {
	return files.CopyTree(ctx, source, dest, ownerName, preserveOwner)
}

// PrivateFile rejects foreign ownership, links and public artifact inputs.
func PrivateFile(path string) error { return files.PrivateFile(path) }
