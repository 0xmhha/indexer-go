package compiler

import (
	"fmt"
	"strings"
)

// commitMarker separates the release from the commit of a full version.
const commitMarker = "+commit."

// permitAll is the check of a request no entry limits to certain builds.
func permitAll(string) error { return nil }

// allowedBuilds applies the allow list to a requested version, before anything
// is looked up. An empty list permits everything.
//
// The returned check takes the full version of the build about to be used. A
// request without a commit that only entries with a commit permit names no
// particular build, so what it resolves to has to be compared again.
func allowedBuilds(allowed []string, version string) (func(full string) error, error) {
	if len(allowed) == 0 {
		return permitAll, nil
	}

	release, _, isFull := strings.Cut(version, commitMarker)
	var builds []string
	for _, entry := range allowed {
		entry = NormalizeVersion(entry)
		entryRelease, _, entryIsFull := strings.Cut(entry, commitMarker)
		switch {
		case !entryIsFull && entryRelease == release:
			return permitAll, nil
		// Commits are hexadecimal, so case carries no meaning.
		case entryIsFull && isFull && strings.EqualFold(entry, version):
			return permitAll, nil
		case entryIsFull && !isFull && entryRelease == release:
			builds = append(builds, entry)
		}
	}
	if len(builds) == 0 {
		return nil, fmt.Errorf("%w: %s", ErrVersionNotAllowed, version)
	}

	return func(full string) error {
		for _, build := range builds {
			if strings.EqualFold(build, full) {
				return nil
			}
		}
		return fmt.Errorf("%w: %s is permitted only as %s, and %s is not one of these (a file without a commit in its name cannot be checked)",
			ErrVersionNotAllowed, version, strings.Join(builds, ", "), full)
	}, nil
}
