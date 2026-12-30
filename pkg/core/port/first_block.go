package port

import "context"

// FirstBlockReader is implemented by a store that finds its lowest stored
// block in the block records themselves. A store needs it when not every
// stored block can be found another way: a Pebble database written by an
// earlier release has no time index entry for its older blocks.
type FirstBlockReader interface {
	// FirstBlockHeight returns the height of the lowest stored block, or
	// ErrNotFound when no block is stored.
	FirstBlockHeight(ctx context.Context) (uint64, error)
}
