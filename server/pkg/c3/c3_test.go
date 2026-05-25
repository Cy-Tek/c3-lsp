package c3

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

// TestKeywords_matchC3Version08Surface verifies that completions and keyword
// filtering use the C3 0.8 spellings for renamed primitive and compile-time
// builtins.
func TestKeywords_matchC3Version08Surface(t *testing.T) {
	keywords := Keywords()

	assert.Contains(t, keywords, "sz")
	assert.Contains(t, keywords, "untypedlist")
	assert.Contains(t, keywords, "$expand")
	assert.Contains(t, keywords, "$reflect")
	assert.Contains(t, keywords, "$Typeof")
	assert.Contains(t, keywords, "$Typefrom")

	assert.NotContains(t, keywords, "isz")
	assert.NotContains(t, keywords, "$evaltype")
	assert.NotContains(t, keywords, "$sizeof")
	assert.NotContains(t, keywords, "$typeof")
	assert.NotContains(t, keywords, "$typefrom")
	assert.NotContains(t, keywords, "$vacount")
	assert.NotContains(t, keywords, "$vasplat")
}

// TestAttributes_includeBuiltinCompletionSurface verifies common built-in
// attributes remain available to @-prefixed completion requests.
func TestAttributes_includeBuiltinCompletionSurface(t *testing.T) {
	attributes := Attributes()

	assert.Contains(t, attributes, "@cname")
	assert.Contains(t, attributes, "@test")
	assert.Contains(t, attributes, "@benchmark")
	assert.Contains(t, attributes, "@nodiscard")
	assert.Contains(t, attributes, "@wasm")
}
