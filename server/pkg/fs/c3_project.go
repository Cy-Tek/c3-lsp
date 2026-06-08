package fs

import (
	"archive/zip"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
)

// C3ProjectConfig represents the relevant fields from a C3 project.json file.
type C3ProjectConfig struct {
	// Sources lists the project source files or directories compiled for normal
	// targets. Entries are resolved relative to the project.json directory.
	Sources []string `json:"sources"`

	// TestSources lists source files or directories compiled for test targets.
	// The LSP indexes them with normal sources so test files get project context.
	TestSources []string `json:"test-sources"`

	// DependencySearchPaths lists directories searched for declared .c3l
	// dependencies, resolved relative to the project.json directory.
	DependencySearchPaths []string `json:"dependency-search-paths"`

	// Dependencies lists .c3l library names used by this project.
	Dependencies []string `json:"dependencies"`
}

// C3LibraryManifest represents the source-list portion of a .c3l manifest.
type C3LibraryManifest struct {
	Sources []string `json:"sources"`
}

// DependencyResolution holds the result of resolving a dependency.
type DependencyResolution struct {
	// Name is the dependency name as declared in project.json.
	Name string
	// Path is the resolved absolute path to the .c3l directory or archive,
	// empty when no matching dependency was found.
	Path string
	// Found indicates whether the dependency was located.
	Found bool
}

// ReadC3ProjectConfig reads and parses the project.json file from the given directory.
// Returns nil (no error) if the file doesn't exist - the project may simply not have one.
func ReadC3ProjectConfig(projectDir string) (*C3ProjectConfig, error) {
	configPath := filepath.Join(projectDir, "project.json")

	data, err := os.ReadFile(configPath)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, fmt.Errorf("error reading project.json: %w", err)
	}

	var config C3ProjectConfig
	if err := json.Unmarshal(normalizeC3JSON(data), &config); err != nil {
		return nil, fmt.Errorf("error parsing project.json: %w", err)
	}

	return &config, nil
}

// ScanProjectForC3 scans projectDir using project.json sources when available.
//
// C3 projects can contain stale experiments or generated files outside the
// declared source roots. Following the project source lists keeps the LSP's
// workspace index aligned with the compiler and prevents duplicate same-module
// declarations from unrelated files from entering completion scope.
func ScanProjectForC3(projectDir string) ([]string, error) {
	config, err := ReadC3ProjectConfig(projectDir)
	if err != nil {
		return nil, err
	}
	if config == nil || (len(config.Sources) == 0 && len(config.TestSources) == 0) {
		return ScanForC3(projectDir)
	}

	sources := make([]string, 0, len(config.Sources)+len(config.TestSources))
	sources = append(sources, config.Sources...)
	sources = append(sources, config.TestSources...)

	return scanC3Sources(projectDir, sources)
}

// normalizeC3JSON converts C3 project-style JSON into strict JSON accepted by
// Go's standard decoder. C3 manifests commonly allow comments and trailing
// commas in generated templates, while encoding/json intentionally rejects both.
// Keeping the normalization local to manifest reads preserves strict decoding
// for the actual object model while matching the syntax users see in C3 files.
func normalizeC3JSON(data []byte) []byte {
	return stripJSONTrailingCommas(stripJSONComments(data))
}

// stripJSONComments removes the // and /* */ comments accepted by C3 project
// files while preserving comment-like text inside JSON strings.
func stripJSONComments(data []byte) []byte {
	text := string(data)
	var out strings.Builder
	out.Grow(len(text))

	inString := false
	escaped := false
	for i := 0; i < len(text); i++ {
		ch := text[i]

		if inString {
			out.WriteByte(ch)
			if escaped {
				escaped = false
				continue
			}
			if ch == '\\' {
				escaped = true
				continue
			}
			if ch == '"' {
				inString = false
			}
			continue
		}

		if ch == '"' {
			inString = true
			out.WriteByte(ch)
			continue
		}

		if ch == '/' && i+1 < len(text) {
			next := text[i+1]
			if next == '/' {
				for i < len(text) && text[i] != '\n' {
					i++
				}
				if i < len(text) {
					out.WriteByte(text[i])
				}
				continue
			}
			if next == '*' {
				i += 2
				for i+1 < len(text) && !(text[i] == '*' && text[i+1] == '/') {
					if text[i] == '\n' {
						out.WriteByte('\n')
					}
					i++
				}
				i++
				continue
			}
		}

		out.WriteByte(ch)
	}

	return []byte(out.String())
}

// stripJSONTrailingCommas removes commas that are immediately followed by a
// closing object or array delimiter outside strings. The helper runs after
// comment removal so the lookahead only needs to consider whitespace and JSON
// delimiters, and it preserves all other commas for the standard decoder.
func stripJSONTrailingCommas(data []byte) []byte {
	text := string(data)
	var out strings.Builder
	out.Grow(len(text))

	inString := false
	escaped := false
	for i := 0; i < len(text); i++ {
		ch := text[i]

		if inString {
			out.WriteByte(ch)
			if escaped {
				escaped = false
				continue
			}
			if ch == '\\' {
				escaped = true
				continue
			}
			if ch == '"' {
				inString = false
			}
			continue
		}

		if ch == '"' {
			inString = true
			out.WriteByte(ch)
			continue
		}

		if ch == ',' {
			next := i + 1
			for next < len(text) {
				switch text[next] {
				case ' ', '\t', '\r', '\n':
					next++
					continue
				}
				break
			}
			if next < len(text) && (text[next] == '}' || text[next] == ']') {
				continue
			}
		}

		out.WriteByte(ch)
	}

	return []byte(out.String())
}

// FindC3ProjectRoot searches startDir and its parents for the nearest project.json.
//
// The returned root is the directory containing project.json. If no project file
// is found before the filesystem root, found is false and root is empty. The
// helper lets LSP workspace initialization start from a nested source directory
// while still resolving dependency-search-paths relative to the C3 project root.
func FindC3ProjectRoot(startDir string) (root string, found bool, err error) {
	current, err := filepath.Abs(startDir)
	if err != nil {
		return "", false, fmt.Errorf("error resolving project root start directory: %w", err)
	}

	for {
		configPath := filepath.Join(current, "project.json")
		info, statErr := os.Stat(configPath)
		if statErr == nil && !info.IsDir() {
			return current, true, nil
		}
		if statErr != nil && !os.IsNotExist(statErr) {
			return "", false, fmt.Errorf("error checking project.json: %w", statErr)
		}

		parent := filepath.Dir(current)
		if parent == current {
			return "", false, nil
		}
		current = parent
	}
}

// ResolveDependencies resolves each dependency declared in the project config by
// searching for <dep-name>.c3l directories or archives under each dependency-search-path.
// Search paths are resolved relative to projectDir.
//
// The C3 compiler resolves dependencies by looking for a package named
// "<dependency>.c3l" under each path listed in "dependency-search-paths".
// The search paths themselves are relative to the project.json location.
func ResolveDependencies(projectDir string, config *C3ProjectConfig) []DependencyResolution {
	if config == nil || len(config.Dependencies) == 0 {
		return nil
	}

	var results []DependencyResolution

	for _, dep := range config.Dependencies {
		resolution := DependencyResolution{Name: dep}

		for _, searchPath := range config.DependencySearchPaths {
			// Resolve search path relative to project directory
			absSearchPath := searchPath
			if !filepath.IsAbs(searchPath) {
				absSearchPath = filepath.Join(projectDir, searchPath)
			}
			absSearchPath = filepath.Clean(absSearchPath)

			// Look for <dep-name>.c3l as either an unpacked directory or an
			// archive file. c3c accepts fetched .c3l archives directly, while
			// local development often uses unpacked directories.
			c3lDir := filepath.Join(absSearchPath, dep+".c3l")
			info, err := os.Stat(c3lDir)
			if err == nil && (info.IsDir() || info.Mode().IsRegular()) {
				resolution.Path = c3lDir
				resolution.Found = true
				break
			}
		}

		results = append(results, resolution)
	}

	return results
}

// ScanDependencyForC3 scans a resolved .c3l library directory or archive for
// .c3 and .c3i files.
//
// If manifest.json declares sources, the scan follows those source entries so
// libraries that keep code under src/** are indexed the same way the C3 compiler
// sees them. Without a manifest source list, it falls back to the historical
// top-level scan of the .c3l package. Archive entries are extracted into the
// LSP cache and returned as normal filesystem paths so the rest of the parser
// pipeline can read them with the same path-based document flow as directories.
func ScanDependencyForC3(c3lPath string) ([]string, error) {
	info, err := os.Stat(c3lPath)
	if err != nil {
		return nil, fmt.Errorf("error reading .c3l package %s: %w", c3lPath, err)
	}
	if !info.IsDir() {
		if !info.Mode().IsRegular() {
			return nil, fmt.Errorf(".c3l package %s is neither a directory nor a regular file", c3lPath)
		}
		return scanArchiveDependencyForC3(c3lPath, info)
	}

	manifest, err := readC3LibraryManifest(c3lPath)
	if err != nil {
		return nil, err
	}
	if manifest != nil && len(manifest.Sources) > 0 {
		return scanC3Sources(c3lPath, manifest.Sources)
	}

	return scanTopLevelC3Files(c3lPath)
}

// scanArchiveDependencyForC3 scans a fetched .c3l zip archive for source files
// and extracts the selected entries into a deterministic cache directory. The
// cache key includes the archive path, size, and modification time so replacing
// a package at the same path produces a fresh extraction location.
func scanArchiveDependencyForC3(c3lPath string, info os.FileInfo) ([]string, error) {
	reader, err := zip.OpenReader(c3lPath)
	if err != nil {
		return nil, fmt.Errorf("error opening .c3l archive %s: %w", c3lPath, err)
	}
	defer reader.Close()

	manifest, err := readC3LibraryManifestFromArchive(&reader.Reader)
	if err != nil {
		return nil, err
	}

	entries := topLevelC3ArchiveEntries(reader.File)
	if manifest != nil && len(manifest.Sources) > 0 {
		entries = c3ArchiveEntriesForSources(reader.File, manifest.Sources)
	}

	extractRoot, err := c3LibraryArchiveCacheRoot(c3lPath, info)
	if err != nil {
		return nil, err
	}
	if err := os.RemoveAll(extractRoot); err != nil {
		return nil, fmt.Errorf("error clearing .c3l archive cache %s: %w", extractRoot, err)
	}
	if err := os.MkdirAll(extractRoot, 0755); err != nil {
		return nil, fmt.Errorf("error creating .c3l archive cache %s: %w", extractRoot, err)
	}

	files := make([]string, 0, len(entries))
	for _, entry := range entries {
		extractedPath, err := extractArchiveSourceEntry(extractRoot, entry)
		if err != nil {
			return nil, err
		}
		files = append(files, extractedPath)
	}

	return files, nil
}

// readC3LibraryManifestFromArchive reads manifest.json from an archive and
// returns nil when the package has no manifest entry.
func readC3LibraryManifestFromArchive(reader *zip.Reader) (*C3LibraryManifest, error) {
	for _, entry := range reader.File {
		if filepath.Clean(entry.Name) != "manifest.json" {
			continue
		}

		content, err := readArchiveEntry(entry)
		if err != nil {
			return nil, fmt.Errorf("error reading manifest.json in archive: %w", err)
		}

		var manifest C3LibraryManifest
		if err := json.Unmarshal(normalizeC3JSON(content), &manifest); err != nil {
			return nil, fmt.Errorf("error parsing manifest.json in archive: %w", err)
		}
		return &manifest, nil
	}

	return nil, nil
}

// topLevelC3ArchiveEntries returns only top-level .c3/.c3i entries from an
// archive, matching the fallback used for unpacked packages without manifest
// sources.
func topLevelC3ArchiveEntries(entries []*zip.File) []*zip.File {
	var sources []*zip.File
	seen := make(map[string]bool)
	for _, entry := range entries {
		cleanName, ok := cleanArchiveEntryName(entry.Name)
		if !ok || strings.Contains(cleanName, "/") {
			continue
		}
		if appendArchiveEntry(entry, cleanName, seen) {
			sources = append(sources, entry)
		}
	}
	return sources
}

// c3ArchiveEntriesForSources expands a manifest source list against archive
// entries. It supports direct files, directory prefixes, and the common
// recursive /** suffix used by C3 project and library manifests.
func c3ArchiveEntriesForSources(entries []*zip.File, sources []string) []*zip.File {
	var files []*zip.File
	seen := make(map[string]bool)

	for _, source := range sources {
		source = filepath.ToSlash(filepath.Clean(source))
		recursive := strings.HasSuffix(source, "/**")
		if recursive {
			source = strings.TrimSuffix(source, "/**")
		}
		source = strings.Trim(source, "/")

		for _, entry := range entries {
			cleanName, ok := cleanArchiveEntryName(entry.Name)
			if !ok || !archiveEntryMatchesSource(cleanName, source, recursive) {
				continue
			}
			if appendArchiveEntry(entry, cleanName, seen) {
				files = append(files, entry)
			}
		}
	}

	return files
}

// archiveEntryMatchesSource reports whether a sanitized archive entry belongs
// to a manifest source. Directory sources match all nested entries, recursive
// sources do the same explicitly, and file sources match exactly.
func archiveEntryMatchesSource(entryName string, source string, recursive bool) bool {
	if source == "." || source == "" {
		return recursive || !strings.Contains(entryName, "/")
	}
	if entryName == source {
		return true
	}
	return recursive && strings.HasPrefix(entryName, source+"/")
}

// appendArchiveEntry records a source archive entry once and returns whether it
// should be appended to the caller's result slice.
func appendArchiveEntry(entry *zip.File, cleanName string, seen map[string]bool) bool {
	if entry.FileInfo().IsDir() || !isC3SourcePath(cleanName) || seen[cleanName] {
		return false
	}
	seen[cleanName] = true
	return true
}

// extractArchiveSourceEntry writes a single sanitized archive source entry
// under extractRoot and returns the extracted path.
func extractArchiveSourceEntry(extractRoot string, entry *zip.File) (string, error) {
	cleanName, ok := cleanArchiveEntryName(entry.Name)
	if !ok {
		return "", fmt.Errorf("unsafe .c3l archive entry path %q", entry.Name)
	}

	targetPath := filepath.Join(extractRoot, filepath.FromSlash(cleanName))
	if err := os.MkdirAll(filepath.Dir(targetPath), 0755); err != nil {
		return "", fmt.Errorf("error creating cache directory for %s: %w", targetPath, err)
	}

	content, err := readArchiveEntry(entry)
	if err != nil {
		return "", fmt.Errorf("error reading .c3l archive entry %s: %w", entry.Name, err)
	}
	if err := os.WriteFile(targetPath, content, 0644); err != nil {
		return "", fmt.Errorf("error writing cached .c3l source %s: %w", targetPath, err)
	}

	return targetPath, nil
}

// readArchiveEntry reads one zip entry and closes its underlying stream.
func readArchiveEntry(entry *zip.File) ([]byte, error) {
	reader, err := entry.Open()
	if err != nil {
		return nil, err
	}
	defer reader.Close()

	return io.ReadAll(reader)
}

// cleanArchiveEntryName normalizes an archive path and rejects absolute paths
// or parent-directory escapes before extraction or source matching.
func cleanArchiveEntryName(name string) (string, bool) {
	slashName := filepath.ToSlash(name)
	cleanName := strings.TrimPrefix(filepath.Clean(slashName), string(filepath.Separator))
	cleanName = filepath.ToSlash(cleanName)
	if cleanName == "." || cleanName == "" || filepath.IsAbs(slashName) || strings.HasPrefix(cleanName, "../") || cleanName == ".." {
		return "", false
	}
	return cleanName, true
}

// c3LibraryArchiveCacheRoot returns the cache directory where source entries
// from an archive should be extracted for parser indexing.
func c3LibraryArchiveCacheRoot(c3lPath string, info os.FileInfo) (string, error) {
	cacheDir, err := os.UserCacheDir()
	if err != nil {
		return "", fmt.Errorf("error resolving user cache directory: %w", err)
	}

	hash := sha256.Sum256([]byte(fmt.Sprintf("%s:%d:%d", c3lPath, info.Size(), info.ModTime().UnixNano())))
	return filepath.Join(cacheDir, "c3-lsp", "c3l", hex.EncodeToString(hash[:16])), nil
}

// readC3LibraryManifest reads the manifest source list for a .c3l library. It
// returns nil when the library has no manifest so older flat libraries still use
// the top-level fallback scanner.
func readC3LibraryManifest(c3lPath string) (*C3LibraryManifest, error) {
	manifestPath := filepath.Join(c3lPath, "manifest.json")
	data, err := os.ReadFile(manifestPath)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, fmt.Errorf("error reading manifest.json in %s: %w", c3lPath, err)
	}

	var manifest C3LibraryManifest
	if err := json.Unmarshal(normalizeC3JSON(data), &manifest); err != nil {
		return nil, fmt.Errorf("error parsing manifest.json in %s: %w", c3lPath, err)
	}

	return &manifest, nil
}

// scanC3Sources expands a C3 source list relative to root. It supports direct
// files, directories, and the common recursive `/**` suffix used by C3 project
// and library manifests.
func scanC3Sources(root string, sources []string) ([]string, error) {
	seen := make(map[string]bool)
	var files []string

	for _, source := range sources {
		source = filepath.Clean(source)
		if strings.HasSuffix(source, string(filepath.Separator)+"**") || strings.HasSuffix(source, "/**") {
			base := strings.TrimSuffix(strings.TrimSuffix(source, "/**"), string(filepath.Separator)+"**")
			if err := appendC3FilesRecursive(filepath.Join(root, base), seen, &files); err != nil {
				return nil, err
			}
			continue
		}

		path := filepath.Join(root, source)
		info, err := os.Stat(path)
		if err != nil {
			if os.IsNotExist(err) {
				continue
			}
			return nil, fmt.Errorf("error checking source %s: %w", path, err)
		}
		if info.IsDir() {
			if err := appendC3FilesRecursive(path, seen, &files); err != nil {
				return nil, err
			}
			continue
		}
		appendC3File(path, seen, &files)
	}

	return files, nil
}

// scanTopLevelC3Files scans only direct .c3/.c3i children of c3lPath. This is
// the compatibility fallback for libraries without manifest sources.
func scanTopLevelC3Files(c3lPath string) ([]string, error) {
	var files []string
	entries, err := os.ReadDir(c3lPath)
	if err != nil {
		return nil, fmt.Errorf("error reading .c3l directory %s: %w", c3lPath, err)
	}

	seen := make(map[string]bool)
	for _, entry := range entries {
		if entry.IsDir() {
			continue
		}
		appendC3File(filepath.Join(c3lPath, entry.Name()), seen, &files)
	}

	return files, nil
}

// appendC3FilesRecursive walks root and appends each .c3/.c3i source file once.
func appendC3FilesRecursive(root string, seen map[string]bool, files *[]string) error {
	info, err := os.Stat(root)
	if err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		return fmt.Errorf("error checking source directory %s: %w", root, err)
	}
	if !info.IsDir() {
		appendC3File(root, seen, files)
		return nil
	}

	return filepath.WalkDir(root, func(path string, entry os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if entry.IsDir() {
			return nil
		}
		appendC3File(path, seen, files)
		return nil
	})
}

// appendC3File appends path if it is a C3 source file and has not already been
// included through another source-list entry.
func appendC3File(path string, seen map[string]bool, files *[]string) {
	if !isC3SourcePath(path) {
		return
	}
	clean := filepath.Clean(path)
	if seen[clean] {
		return
	}
	seen[clean] = true
	*files = append(*files, clean)
}

// isC3SourcePath reports whether a path names a C3 implementation or interface
// source file.
func isC3SourcePath(path string) bool {
	ext := filepath.Ext(path)
	return ext == ".c3" || ext == ".c3i"
}
