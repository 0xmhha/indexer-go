package port

import (
	"fmt"
)

// OffsetTooLargeError reports a page request whose offset is above the
// largest offset an API accepts (api.max_offset).
type OffsetTooLargeError struct {
	// Offset is the offset the client asked for. It is the largest int64
	// when the client's number does not fit; Raw then holds the number.
	Offset int64
	// Max is the largest offset the API accepts.
	Max int
	// Raw is the number as the client wrote it, set only when it does not
	// fit an int64 (or is a fraction), so errors do not report a made-up one.
	Raw string
}

func (e *OffsetTooLargeError) Error() string {
	return fmt.Sprintf("offset %v is above the limit %d; page with the after cursor (pageInfo.endCursor or nextCursor) or narrow the block range instead", e.Given(), e.Max)
}

// Given returns the offset as the client sent it: the number, or its text
// when it does not fit an int64.
func (e *OffsetTooLargeError) Given() interface{} {
	if e.Raw != "" {
		return e.Raw
	}
	return e.Offset
}

// CheckOffset returns an *OffsetTooLargeError when offset is above max. A
// max of 0 or less accepts every offset. A negative offset is accepted: the
// APIs read it as no offset.
//
// Offset pages cost time proportional to the offset (the stores read and
// skip every item before the page), so the APIs call CheckOffset before
// they read the store.
func CheckOffset(offset int64, max int) error {
	if max > 0 && offset > int64(max) {
		return &OffsetTooLargeError{Offset: offset, Max: max}
	}
	return nil
}

// OffsetOverflow is CheckOffset for a number above any int64 (or a fraction
// above max), given by its text raw. It returns an *OffsetTooLargeError that
// reports raw, or nil when max is 0 or less.
func OffsetOverflow(raw string, max int) error {
	if max <= 0 {
		return nil
	}
	return &OffsetTooLargeError{Offset: 1<<63 - 1, Max: max, Raw: raw}
}
