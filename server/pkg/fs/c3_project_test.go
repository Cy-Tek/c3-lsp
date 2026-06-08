package fs

import (
	"archive/zip"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestReadC3ProjectConfig_NoFile(t *testing.T) {
	tmpDir := t.TempDir()
	config, err := ReadC3ProjectConfig(tmpDir)
	assert.NoError(t, err)
	assert.Nil(t, config)
}

func TestReadC3ProjectConfig_ValidFile(t *testing.T) {
	tmpDir := t.TempDir()
	projectJSON := `{
		"langrev": "1",
		"dependency-search-paths": ["../lib", "../.."],
		"dependencies": ["mylib", "otherlib"],
		"sources": ["src/**"],
		"test-sources": ["test/**"]
	}`
	err := os.WriteFile(filepath.Join(tmpDir, "project.json"), []byte(projectJSON), 0644)
	require.NoError(t, err)

	config, err := ReadC3ProjectConfig(tmpDir)
	assert.NoError(t, err)
	require.NotNil(t, config)
	assert.Equal(t, []string{"src/**"}, config.Sources)
	assert.Equal(t, []string{"test/**"}, config.TestSources)
	assert.Equal(t, []string{"../lib", "../.."}, config.DependencySearchPaths)
	assert.Equal(t, []string{"mylib", "otherlib"}, config.Dependencies)
}

func TestReadC3ProjectConfig_AllowsC3StyleComments(t *testing.T) {
	tmpDir := t.TempDir()
	projectJSON := `{
		// C3 project files commonly include line comments.
		"dependency-search-paths": ["../lib"],
		"dependencies": ["mylib"], /* and block comments */
		"authors": ["https://example.com//not-a-comment"]
	}`
	err := os.WriteFile(filepath.Join(tmpDir, "project.json"), []byte(projectJSON), 0644)
	require.NoError(t, err)

	config, err := ReadC3ProjectConfig(tmpDir)
	assert.NoError(t, err)
	require.NotNil(t, config)
	assert.Equal(t, []string{"../lib"}, config.DependencySearchPaths)
	assert.Equal(t, []string{"mylib"}, config.Dependencies)
}

func TestReadC3ProjectConfig_AllowsTrailingCommas(t *testing.T) {
	tmpDir := t.TempDir()
	projectJSON := `{
		// c3c-generated project templates commonly leave trailing commas.
		"sources": ["src/**",],
		"targets": {
			"app": {
				"type": "executable",
			},
		},
	}`
	err := os.WriteFile(filepath.Join(tmpDir, "project.json"), []byte(projectJSON), 0644)
	require.NoError(t, err)

	config, err := ReadC3ProjectConfig(tmpDir)
	assert.NoError(t, err)
	require.NotNil(t, config)
	assert.Equal(t, []string{"src/**"}, config.Sources)
}

func TestReadC3ProjectConfig_NoDependencies(t *testing.T) {
	tmpDir := t.TempDir()
	projectJSON := `{
		"langrev": "1",
		"sources": ["src/**"]
	}`
	err := os.WriteFile(filepath.Join(tmpDir, "project.json"), []byte(projectJSON), 0644)
	require.NoError(t, err)

	config, err := ReadC3ProjectConfig(tmpDir)
	assert.NoError(t, err)
	require.NotNil(t, config)
	assert.Empty(t, config.DependencySearchPaths)
	assert.Empty(t, config.Dependencies)
}

func TestReadC3ProjectConfig_InvalidJSON(t *testing.T) {
	tmpDir := t.TempDir()
	err := os.WriteFile(filepath.Join(tmpDir, "project.json"), []byte("not json"), 0644)
	require.NoError(t, err)

	config, err := ReadC3ProjectConfig(tmpDir)
	assert.Error(t, err)
	assert.Nil(t, config)
}

func TestFindC3ProjectRoot_FindsNearestProjectJSON(t *testing.T) {
	tmpDir := t.TempDir()
	outerProject := filepath.Join(tmpDir, "outer")
	innerProject := filepath.Join(outerProject, "src", "feature")
	nestedDir := filepath.Join(innerProject, "module")
	require.NoError(t, os.MkdirAll(nestedDir, 0755))
	require.NoError(t, os.WriteFile(filepath.Join(outerProject, "project.json"), []byte("{}"), 0644))
	require.NoError(t, os.WriteFile(filepath.Join(innerProject, "project.json"), []byte("{}"), 0644))

	root, found, err := FindC3ProjectRoot(nestedDir)
	require.NoError(t, err)
	assert.True(t, found)
	assert.Equal(t, innerProject, root)
}

func TestFindC3ProjectRoot_NotFound(t *testing.T) {
	tmpDir := t.TempDir()
	nestedDir := filepath.Join(tmpDir, "src", "feature")
	require.NoError(t, os.MkdirAll(nestedDir, 0755))

	root, found, err := FindC3ProjectRoot(nestedDir)
	require.NoError(t, err)
	assert.False(t, found)
	assert.Empty(t, root)
}

func TestResolveDependencies_NilConfig(t *testing.T) {
	results := ResolveDependencies("/some/path", nil)
	assert.Nil(t, results)
}

func TestResolveDependencies_NoDependencies(t *testing.T) {
	config := &C3ProjectConfig{
		DependencySearchPaths: []string{"lib"},
	}
	results := ResolveDependencies("/some/path", config)
	assert.Nil(t, results)
}

func TestResolveDependencies_Found(t *testing.T) {
	// Create temp structure:
	//   projectDir/
	//   lib/
	//     mylib.c3l/
	//       types.c3
	tmpDir := t.TempDir()
	projectDir := filepath.Join(tmpDir, "project")
	libDir := filepath.Join(tmpDir, "lib", "mylib.c3l")
	require.NoError(t, os.MkdirAll(projectDir, 0755))
	require.NoError(t, os.MkdirAll(libDir, 0755))
	require.NoError(t, os.WriteFile(filepath.Join(libDir, "types.c3"), []byte("module mylib;"), 0644))

	config := &C3ProjectConfig{
		DependencySearchPaths: []string{"../lib"},
		Dependencies:          []string{"mylib"},
	}

	results := ResolveDependencies(projectDir, config)
	require.Len(t, results, 1)
	assert.True(t, results[0].Found)
	assert.Equal(t, "mylib", results[0].Name)
	assert.Equal(t, libDir, results[0].Path)
}

func TestResolveDependencies_FoundArchive(t *testing.T) {
	tmpDir := t.TempDir()
	projectDir := filepath.Join(tmpDir, "project")
	libDir := filepath.Join(projectDir, "lib")
	c3lArchive := filepath.Join(libDir, "mylib.c3l")
	require.NoError(t, os.MkdirAll(libDir, 0755))
	require.NoError(t, writeZipArchive(c3lArchive, map[string]string{
		"mylib.c3i": "module mylib;",
	}))

	config := &C3ProjectConfig{
		DependencySearchPaths: []string{"lib"},
		Dependencies:          []string{"mylib"},
	}

	results := ResolveDependencies(projectDir, config)
	require.Len(t, results, 1)
	assert.True(t, results[0].Found)
	assert.Equal(t, "mylib", results[0].Name)
	assert.Equal(t, c3lArchive, results[0].Path)
}

func TestResolveDependencies_NotFound(t *testing.T) {
	tmpDir := t.TempDir()
	projectDir := filepath.Join(tmpDir, "project")
	require.NoError(t, os.MkdirAll(projectDir, 0755))

	config := &C3ProjectConfig{
		DependencySearchPaths: []string{"../lib"},
		Dependencies:          []string{"nonexistent"},
	}

	results := ResolveDependencies(projectDir, config)
	require.Len(t, results, 1)
	assert.False(t, results[0].Found)
	assert.Equal(t, "nonexistent", results[0].Name)
	assert.Empty(t, results[0].Path)
}

func TestResolveDependencies_MultipleSearchPaths(t *testing.T) {
	// Dependency is in the second search path
	tmpDir := t.TempDir()
	projectDir := filepath.Join(tmpDir, "examples", "myproject")
	// First search path has nothing
	require.NoError(t, os.MkdirAll(filepath.Join(tmpDir, "lib1"), 0755))
	// Second search path has the lib
	lib2Dir := filepath.Join(tmpDir, "lib2", "mylib.c3l")
	require.NoError(t, os.MkdirAll(projectDir, 0755))
	require.NoError(t, os.MkdirAll(lib2Dir, 0755))

	config := &C3ProjectConfig{
		DependencySearchPaths: []string{"../../lib1", "../../lib2"},
		Dependencies:          []string{"mylib"},
	}

	results := ResolveDependencies(projectDir, config)
	require.Len(t, results, 1)
	assert.True(t, results[0].Found)
	assert.Equal(t, lib2Dir, results[0].Path)
}

func TestResolveDependencies_AbsoluteSearchPath(t *testing.T) {
	tmpDir := t.TempDir()
	projectDir := filepath.Join(tmpDir, "project")
	libDir := filepath.Join(tmpDir, "abs_lib", "mylib.c3l")
	require.NoError(t, os.MkdirAll(projectDir, 0755))
	require.NoError(t, os.MkdirAll(libDir, 0755))

	config := &C3ProjectConfig{
		DependencySearchPaths: []string{filepath.Join(tmpDir, "abs_lib")},
		Dependencies:          []string{"mylib"},
	}

	results := ResolveDependencies(projectDir, config)
	require.Len(t, results, 1)
	assert.True(t, results[0].Found)
	assert.Equal(t, libDir, results[0].Path)
}

func TestScanDependencyForC3_ManifestSources(t *testing.T) {
	tmpDir := t.TempDir()
	c3lDir := filepath.Join(tmpDir, "mylib.c3l")
	srcDir := filepath.Join(c3lDir, "src", "mylib", "nested")
	require.NoError(t, os.MkdirAll(srcDir, 0755))

	require.NoError(t, os.WriteFile(filepath.Join(c3lDir, "manifest.json"), []byte(`{
		// Real .c3l manifests use recursive source globs.
		"sources": ["src/**", "mylib.c3i"]
	}`), 0644))
	require.NoError(t, os.WriteFile(filepath.Join(c3lDir, "mylib.c3i"), []byte("module mylib;"), 0644))
	require.NoError(t, os.WriteFile(filepath.Join(srcDir, "api.c3"), []byte("module mylib::nested;"), 0644))
	require.NoError(t, os.WriteFile(filepath.Join(c3lDir, "top_level_ignored.c3"), []byte("module ignored;"), 0644))
	require.NoError(t, os.WriteFile(filepath.Join(srcDir, "not_c3.txt"), []byte("ignored"), 0644))

	files, err := ScanDependencyForC3(c3lDir)
	assert.NoError(t, err)
	assert.Len(t, files, 2)
	assert.Contains(t, files, filepath.Join(c3lDir, "mylib.c3i"))
	assert.Contains(t, files, filepath.Join(srcDir, "api.c3"))
}

func TestScanProjectForC3_UsesProjectSources(t *testing.T) {
	tmpDir := t.TempDir()
	srcDir := filepath.Join(tmpDir, "src")
	testDir := filepath.Join(tmpDir, "test")
	require.NoError(t, os.MkdirAll(srcDir, 0755))
	require.NoError(t, os.MkdirAll(testDir, 0755))

	require.NoError(t, os.WriteFile(filepath.Join(tmpDir, "project.json"), []byte(`{
		"sources": ["src/**"],
		"test-sources": ["test/**"]
	}`), 0644))
	require.NoError(t, os.WriteFile(filepath.Join(tmpDir, "main.c3"), []byte("module stale;"), 0644))
	require.NoError(t, os.WriteFile(filepath.Join(srcDir, "main.c3"), []byte("module app;"), 0644))
	require.NoError(t, os.WriteFile(filepath.Join(testDir, "app_test.c3"), []byte("module test;"), 0644))

	files, err := ScanProjectForC3(tmpDir)
	require.NoError(t, err)
	assert.ElementsMatch(t, []string{
		filepath.Join(srcDir, "main.c3"),
		filepath.Join(testDir, "app_test.c3"),
	}, files)
}

func TestScanProjectForC3_UsesProjectSourcesWithTrailingCommas(t *testing.T) {
	tmpDir := t.TempDir()
	srcDir := filepath.Join(tmpDir, "src")
	require.NoError(t, os.MkdirAll(srcDir, 0755))

	require.NoError(t, os.WriteFile(filepath.Join(tmpDir, "project.json"), []byte(`{
		"sources": ["src/**",],
		"targets": {
			"app": {
				"type": "executable",
			},
		},
	}`), 0644))
	require.NoError(t, os.WriteFile(filepath.Join(tmpDir, "main.c3"), []byte("module stale;"), 0644))
	require.NoError(t, os.WriteFile(filepath.Join(srcDir, "main.c3"), []byte("module app;"), 0644))

	files, err := ScanProjectForC3(tmpDir)
	require.NoError(t, err)
	assert.Equal(t, []string{filepath.Join(srcDir, "main.c3")}, files)
}

func TestScanDependencyForC3_NoManifestFallsBackToTopLevel(t *testing.T) {
	tmpDir := t.TempDir()
	c3lDir := filepath.Join(tmpDir, "mylib.c3l")
	require.NoError(t, os.MkdirAll(c3lDir, 0755))

	// Create various files
	require.NoError(t, os.WriteFile(filepath.Join(c3lDir, "types.c3"), []byte("module mylib;"), 0644))
	require.NoError(t, os.WriteFile(filepath.Join(c3lDir, "api.c3i"), []byte("module mylib;"), 0644))
	require.NoError(t, os.WriteFile(filepath.Join(c3lDir, "stubs.c"), []byte("// c code"), 0644))

	// Create a subdirectory (should not be scanned by fallback mode)
	subDir := filepath.Join(c3lDir, "linux-x64")
	require.NoError(t, os.MkdirAll(subDir, 0755))
	require.NoError(t, os.WriteFile(filepath.Join(subDir, "platform.c3"), []byte("module mylib;"), 0644))

	files, err := ScanDependencyForC3(c3lDir)
	assert.NoError(t, err)
	assert.Len(t, files, 2)

	// Check we got the right files (order may vary)
	var names []string
	for _, f := range files {
		names = append(names, filepath.Base(f))
	}
	assert.Contains(t, names, "types.c3")
	assert.Contains(t, names, "api.c3i")
}

func TestScanDependencyForC3_ManifestWithoutSourcesFallsBackToTopLevel(t *testing.T) {
	tmpDir := t.TempDir()
	c3lDir := filepath.Join(tmpDir, "imgui.c3l")
	require.NoError(t, os.MkdirAll(c3lDir, 0755))

	require.NoError(t, os.WriteFile(filepath.Join(c3lDir, "manifest.json"), []byte(`{
		"provides": "imgui",
		"targets": {
			"macos-aarch64": {
				"linked-libraries": ["cimgui", "cimplot", "filedialog"]
			}
		}
	}`), 0644))
	require.NoError(t, os.WriteFile(filepath.Join(c3lDir, "imgui.c3"), []byte("module ig;"), 0644))
	require.NoError(t, os.WriteFile(filepath.Join(c3lDir, "implot.c3"), []byte("module ipl;"), 0644))
	require.NoError(t, os.WriteFile(filepath.Join(c3lDir, "filedialog.c3"), []byte("module igfd;"), 0644))

	files, err := ScanDependencyForC3(c3lDir)
	require.NoError(t, err)

	var names []string
	for _, file := range files {
		names = append(names, filepath.Base(file))
	}
	assert.ElementsMatch(t, []string{"imgui.c3", "implot.c3", "filedialog.c3"}, names)
}

func TestScanDependencyForC3_ArchiveNoManifestFallsBackToTopLevel(t *testing.T) {
	tmpDir := t.TempDir()
	c3lArchive := filepath.Join(tmpDir, "mylib.c3l")
	require.NoError(t, writeZipArchive(c3lArchive, map[string]string{
		"api.c3i":                 "module mylib;",
		"types.c3":                "module mylib;",
		"stubs.c":                 "// ignored",
		"linux-x64/platform.c3":   "module ignored;",
		"linux-x64/libmylib.a":    "",
		"nested/also_ignored.c3i": "module ignored;",
	}))

	files, err := ScanDependencyForC3(c3lArchive)
	assert.NoError(t, err)
	assert.Len(t, files, 2)

	var names []string
	for _, file := range files {
		names = append(names, filepath.Base(file))
		content, readErr := os.ReadFile(file)
		require.NoError(t, readErr)
		assert.Contains(t, string(content), "module mylib;")
	}
	assert.Contains(t, names, "api.c3i")
	assert.Contains(t, names, "types.c3")
}

func TestScanDependencyForC3_NonexistentDir(t *testing.T) {
	files, err := ScanDependencyForC3("/nonexistent/path")
	assert.Error(t, err)
	assert.Nil(t, files)
}

// writeZipArchive creates a minimal .c3l-style zip archive for dependency
// resolution tests. Entry names are written exactly as provided so tests can
// exercise top-level source files, nested platform directories, and manifest
// source matching without depending on fixture files.
func writeZipArchive(path string, entries map[string]string) error {
	file, err := os.Create(path)
	if err != nil {
		return err
	}
	defer file.Close()

	writer := zip.NewWriter(file)
	defer writer.Close()

	for name, content := range entries {
		entry, err := writer.Create(name)
		if err != nil {
			return err
		}
		if _, err := entry.Write([]byte(content)); err != nil {
			return err
		}
	}

	return nil
}
