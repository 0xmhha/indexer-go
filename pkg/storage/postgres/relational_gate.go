package postgres

import "context"

// relationalGate bounds how many connections relational reads take from the
// pool at once.
//
// Only a read that needs a connection of its own passes it: a slot first, then
// the connection. A read inside a snapshot uses the connection its snapshot
// already holds, so it adds none and does not wait here. Hence nobody holds a
// connection while waiting for a slot, and the gate and the pool cannot wait
// for each other.
type relationalGate chan struct{}

// enter waits for a slot until ctx ends.
func (g relationalGate) enter(ctx context.Context) (leave func(), err error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	select {
	case <-ctx.Done():
		return nil, ctx.Err()
	case g <- struct{}{}:
		return func() { <-g }, nil
	}
}
