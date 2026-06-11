package stdlib

import (
	"errors"
	"os"
	"testing"

	"github.com/pherrymason/c3-lsp/pkg/symbols"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/tliron/commonlog"
)

func TestStdlibCachePreservesFunctionDocumentation(t *testing.T) {
	version := "doc-cache-test"
	cacheFile, err := GetStdlibCacheFile(version)
	require.NoError(t, err)
	require.NoError(t, removeFileIfExists(cacheFile))
	t.Cleanup(func() { _ = removeFileIfExists(cacheFile) })

	modules, err := BuildStdlibIndex("/Users/cy-tek/libs/c3/lib", version)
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
	cacheFile, err := GetStdlibCacheFile(version)
	require.NoError(t, err)
	require.NoError(t, removeFileIfExists(cacheFile))
	t.Cleanup(func() { _ = removeFileIfExists(cacheFile) })

	modules, err := BuildStdlibIndex("/Users/cy-tek/libs/c3/lib", version)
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
	cacheFile, err := GetStdlibCacheFile(version)
	require.NoError(t, err)
	require.NoError(t, removeFileIfExists(cacheFile))
	t.Cleanup(func() { _ = removeFileIfExists(cacheFile) })

	modules, err := BuildStdlibIndex("/Users/cy-tek/libs/c3/lib", version)
	require.NoError(t, err)

	assertStdlibMethods(t, modules.Modules(), "String", "starts_with", "split", "to_int", "escape")
	assertStdlibMethods(t, modules.Modules(), "DString", "concat", "append", "reserve")
	assertStdlibMethods(t, modules.Modules(), "ZString", "str_view", "copy", "hash")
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
