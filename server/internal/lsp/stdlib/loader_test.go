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

func removeFileIfExists(path string) error {
	err := os.Remove(path)
	if err == nil || errors.Is(err, os.ErrNotExist) {
		return nil
	}
	return err
}
