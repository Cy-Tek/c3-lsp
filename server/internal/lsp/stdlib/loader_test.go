package stdlib

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/pherrymason/c3-lsp/pkg/symbols"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/tliron/commonlog"
)

func TestStdlibCachePreservesFunctionDocumentation(t *testing.T) {
	version := "doc-cache-test"
	libRoot := writeStdlibLoaderTestFixture(t)
	cacheFile, err := GetStdlibCacheFile(version)
	require.NoError(t, err)
	require.NoError(t, removeFileIfExists(cacheFile))
	t.Cleanup(func() { _ = removeFileIfExists(cacheFile) })

	modules, err := BuildStdlibIndex(libRoot, version)
	require.NoError(t, err)
	require.NoError(t, SaveStdlibToCache(commonlog.MockLogger{}, version, modules))

	loaded, err := LoadStdlibFromCache(commonlog.MockLogger{}, version)
	require.NoError(t, err)

	function := findStdlibFunction(t, loaded.Modules(), "std::io", "eprintfn")
	docComment := function.GetDocComment()
	require.NotNil(t, docComment)
	assert.Contains(t, docComment.GetBody(), "Prints using a 'printf'-style formatting string")
	assert.Contains(t, docComment.DisplayBodyWithContracts(), "### Parameters")
	assert.Contains(t, docComment.DisplayBodyWithContracts(), "- `format` `[in]` - `The printf-style format string`")
	assert.Contains(t, docComment.DisplayBodyWithContracts(), "### Returns")
	assert.Contains(t, docComment.DisplayBodyWithContracts(), "- `the number of characters printed`")
}

func TestStdlibCachePreservesConstDefConstants(t *testing.T) {
	version := "constdef-cache-test"
	libRoot := writeStdlibLoaderTestFixture(t)
	cacheFile, err := GetStdlibCacheFile(version)
	require.NoError(t, err)
	require.NoError(t, removeFileIfExists(cacheFile))
	t.Cleanup(func() { _ = removeFileIfExists(cacheFile) })

	modules, err := BuildStdlibIndex(libRoot, version)
	require.NoError(t, err)
	ansi := findStdlibConstDef(t, modules.Modules(), "std::core::string::ansi", "Ansi")
	require.True(t, ansi.HasConstant("RESET"), "fresh stdlib parse should include Ansi constants")
	require.True(t, ansi.HasConstant("RED"), "fresh stdlib parse should include Ansi constants")

	require.NoError(t, SaveStdlibToCache(commonlog.MockLogger{}, version, modules))

	loaded, err := LoadStdlibFromCache(commonlog.MockLogger{}, version)
	require.NoError(t, err)

	ansi = findStdlibConstDef(t, loaded.Modules(), "std::core::string::ansi", "Ansi")
	assert.True(t, ansi.HasConstant("RESET"), "cached stdlib should include Ansi.RESET")
	assert.True(t, ansi.HasConstant("RED"), "cached stdlib should include Ansi.RED")
}

func TestBuildStdlibIndexPreservesMethodsAfterUnparseableBodies(t *testing.T) {
	version := "stdlib-method-surface-test"
	libRoot := writeStdlibLoaderTestFixture(t)
	cacheFile, err := GetStdlibCacheFile(version)
	require.NoError(t, err)
	require.NoError(t, removeFileIfExists(cacheFile))
	t.Cleanup(func() { _ = removeFileIfExists(cacheFile) })

	modules, err := BuildStdlibIndex(libRoot, version)
	require.NoError(t, err)

	assertStdlibMethods(t, modules.Modules(), "String", "starts_with", "split", "to_int", "escape")
	assertStdlibMethods(t, modules.Modules(), "DString", "concat", "append", "reserve")
	assertStdlibMethods(t, modules.Modules(), "ZString", "str_view", "copy", "hash")
}

// writeStdlibLoaderTestFixture writes the minimal stdlib declaration surface
// needed by the cache and declaration-surface tests. Keeping this fixture local
// makes the stdlib package tests independent of a developer's machine-specific
// C3 installation path.
func writeStdlibLoaderTestFixture(t *testing.T) string {
	t.Helper()

	libRoot := t.TempDir()
	writeTestStdlibFile(t, libRoot, filepath.Join("std", "io", "io.c3"), `module std::io;

<*
Prints using a 'printf'-style formatting string.

@param [in] format : `+"`The printf-style format string`"+`
@return `+"`the number of characters printed`"+`
*>
fn int eprintfn(String format) { return 0; }
`)
	writeTestStdlibFile(t, libRoot, filepath.Join("std", "core", "string", "ansi.c3"), `module std::core::string::ansi;

constdef Ansi : inline String
{
	RESET = "\e[0m",
	RED = "\e[31m",
}
`)
	writeTestStdlibFile(t, libRoot, filepath.Join("std", "core", "string", "string.c3"), `module std::core::string;

struct String {}
struct DString {}
struct ZString {}

fn bool String.starts_with(&self, String prefix) { return true; }
fn String[] String.split(&self, String delimiter) { return {}; }
fn int String.to_int(&self) { return 0; }
fn String String.escape(&self) { return self; }

fn DString DString.concat(&self, DString other) { return self; }
fn void DString.append(&self, String suffix) {}
fn void DString.reserve(&self, sz capacity) {}

fn String ZString.str_view(&self) { return ""; }
fn ZString ZString.copy(&self) { return self; }
fn usz ZString.hash(&self) { return 0; }
`)

	return libRoot
}

// writeTestStdlibFile writes a source file below libRoot, creating parent
// directories so BuildStdlibIndex can scan the fixture like a real stdlib tree.
func writeTestStdlibFile(t *testing.T, libRoot string, relativePath string, source string) {
	t.Helper()

	filePath := filepath.Join(libRoot, relativePath)
	require.NoError(t, os.MkdirAll(filepath.Dir(filePath), 0755))
	require.NoError(t, os.WriteFile(filePath, []byte(source), 0644))
}

func findStdlibFunction(t *testing.T, modules []*symbols.Module, moduleName string, functionName string) *symbols.Function {
	t.Helper()

	for _, module := range modules {
		if module.GetName() != moduleName {
			continue
		}
		function := module.GetChildrenFunctionByName(functionName)
		if function.IsSome() {
			return function.Get()
		}
	}

	t.Fatalf("function %s::%s was not found", moduleName, functionName)
	return nil
}

func assertStdlibMethods(t *testing.T, modules []*symbols.Module, receiverName string, methodNames ...string) {
	t.Helper()

	availableMethods := make(map[string]bool)
	for _, module := range modules {
		for _, function := range module.ChildrenFunctions {
			if function.GetTypeIdentifier() == receiverName {
				availableMethods[function.GetMethodName()] = true
			}
		}
	}

	for _, methodName := range methodNames {
		assert.Truef(t, availableMethods[methodName], "expected %s.%s in stdlib methods", receiverName, methodName)
	}
}

func findStdlibConstDef(t *testing.T, modules []*symbols.Module, moduleName string, constDefName string) *symbols.ConstDef {
	t.Helper()

	for _, module := range modules {
		if module.GetName() != moduleName {
			continue
		}
		constDef, ok := module.ConstDefs[constDefName]
		if ok {
			return constDef
		}
	}

	t.Fatalf("constdef %s::%s was not found", moduleName, constDefName)
	return nil
}

func removeFileIfExists(path string) error {
	err := os.Remove(path)
	if err == nil || errors.Is(err, os.ErrNotExist) {
		return nil
	}
	return err
}
