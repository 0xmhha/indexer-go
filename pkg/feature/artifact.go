package feature

import "fmt"

// ArtifactKey names a value one handler hands to the handlers that run after
// it in the same block, so they need not read it back from storage. A key is
// its name and its type. The package that puts the value declares the key.
type ArtifactKey[T any] struct{ name string }

// NewArtifactKey returns the key of name, by convention prefixed with the
// name of the feature that puts it.
func NewArtifactKey[T any](name string) ArtifactKey[T] { return ArtifactKey[T]{name: name} }

// PutArtifact hands v to the handlers that run after the caller in b. A key
// is put at most once per block: a second Put is an error and changes
// nothing. Putting an empty or nil value differs from not putting one.
//
// v is shared, not copied: neither the producer after the call nor any
// consumer may change it or anything it refers to.
//
// Artifacts live for one run of the handlers over b (one block transaction,
// which a retry runs again from nothing). They are not synchronized: put and
// get them on the goroutine that calls HandleBlock, never from a
// BlockPreparer or from a goroutine a handler starts.
func PutArtifact[T any](b *Block, k ArtifactKey[T], v T) error {
	if _, ok := b.artifacts[k]; ok {
		return fmt.Errorf("artifact %q is put twice in one block", k.name)
	}
	if b.artifacts == nil {
		b.artifacts = map[any]any{}
	}
	b.artifacts[k] = v
	return nil
}

// GetArtifact returns what was put under k in b, and whether anything was.
// Nothing is put when the producer is not part of the run (it is disabled,
// or another feature is backfilled alone), so a consumer then reads storage.
// The order between the features still comes from Requires and Follower. The
// value must not be changed (see PutArtifact).
func GetArtifact[T any](b *Block, k ArtifactKey[T]) (T, bool) {
	v, ok := b.artifacts[k]
	t, _ := v.(T) // a nil interface value has no dynamic type to assert
	return t, ok
}

// resetArtifacts starts a run of the handlers over b.
func (b *Block) resetArtifacts() { b.artifacts = nil }
