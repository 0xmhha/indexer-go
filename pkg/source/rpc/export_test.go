package rpc

// ResetPositionWarnings forgets the position fields already reported, so that
// a test can run more than once in one process.
func ResetPositionWarnings() {
	for i := range positionWarned {
		positionWarned[i].Store(false)
	}
}
