package compiler

import (
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
)

const (
	// solcFilePrefix starts the name of an installed compiler.
	solcFilePrefix = "solc-"
	// windowsOS is the GOOS whose executables carry windowsExeSuffix.
	windowsOS        = "windows"
	windowsExeSuffix = ".exe"
)

// exeSuffix is the file name suffix of executables on this platform.
func exeSuffix() string {
	if runtime.GOOS == windowsOS {
		return windowsExeSuffix
	}
	return ""
}

// solcFileVersion returns the version a file name of BinDir stands for.
// Backups, temporary files and other names stand for none.
func solcFileVersion(name string) (string, bool) {
	version, hasPrefix := strings.CutPrefix(name, solcFilePrefix)
	version, hasSuffix := strings.CutSuffix(version, exeSuffix())
	if !hasPrefix || !hasSuffix || !versionRegex.MatchString(version) {
		return "", false
	}
	return version, true
}

// installedVersions maps each version installed in BinDir to its file.
func (s *SolcCompiler) installedVersions() (map[string]string, error) {
	entries, err := os.ReadDir(s.config.BinDir)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("failed to read bin directory: %w", err)
	}

	installed := make(map[string]string, len(entries))
	for _, entry := range entries {
		version, ok := solcFileVersion(entry.Name())
		if !ok {
			continue
		}
		// Stat follows links, so a link counts as what it points to. One that
		// cannot be followed is no compiler and must not hide the others.
		path := filepath.Join(s.config.BinDir, entry.Name())
		if info, err := os.Stat(path); err != nil || !info.Mode().IsRegular() {
			continue
		}
		installed[version] = path
	}
	return installed, nil
}

// findInstalled returns the path of the installed compiler for a requested
// version. The file named exactly as requested comes first; it is looked up by
// name, so it is found even in a directory that cannot be listed. A request
// without a commit otherwise means the only installed build of that release.
// Files permits refuses are passed over. If nothing else is left, the error is
// ErrCompilerNotFound with the reason.
func (s *SolcCompiler) findInstalled(version string, permits func(full string) error) (string, error) {
	var refusal error
	exact := s.getCompilerPath(version)
	info, err := os.Stat(exact)
	switch {
	case errors.Is(err, fs.ErrNotExist):
	case err != nil:
		return "", fmt.Errorf("failed to check installed compiler: %w", err)
	case info.Mode().IsRegular():
		if refusal = permits(version); refusal == nil {
			return exact, nil
		}
	}

	installed, err := s.installedVersions()
	if err != nil {
		return "", fmt.Errorf("%w: %w", ErrCompilerNotFound, err)
	}

	isFull := strings.Contains(version, commitMarker)
	var matches []string
	for _, candidate := range slices.Sorted(maps.Keys(installed)) {
		sameBuild := isFull && strings.EqualFold(candidate, version)
		buildOfRelease := !isFull && strings.HasPrefix(candidate, version+commitMarker)
		if candidate == version || (!sameBuild && !buildOfRelease) {
			continue
		}
		if err := permits(candidate); err != nil {
			refusal = err
			continue
		}
		matches = append(matches, filepath.Base(installed[candidate]))
	}

	switch {
	case len(matches) == 1:
		return filepath.Join(s.config.BinDir, matches[0]), nil
	case len(matches) > 1:
		return "", fmt.Errorf("%w for %s: %s; request one with its commit", ErrAmbiguousVersion, version, strings.Join(matches, ", "))
	case refusal != nil:
		return "", fmt.Errorf("%w: %w", ErrCompilerNotFound, refusal)
	}
	return "", fmt.Errorf("%w: %s", ErrCompilerNotFound, version)
}

// listDecides reports whether a failed findInstalled can be settled by the
// published build list: it names the build to download, or which one of
// several installed builds is meant.
func listDecides(err error) bool {
	return errors.Is(err, ErrCompilerNotFound) || errors.Is(err, ErrAmbiguousVersion)
}
