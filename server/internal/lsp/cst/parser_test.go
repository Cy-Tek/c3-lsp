package cst

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

// TestParser_acceptsTypedForInitializer guards the embedded tree-sitter grammar
// against a valid C3 loop form used by c3_parser. When this form parses as an
// error, later top-level declarations in the same file can disappear from the
// LSP symbol index.
func TestParser_acceptsTypedForInitializer(t *testing.T) {
	tree := GetParsedTreeFromString(`module lexer;

fn bool is_all_upper(String text)
{
	for (usz i = 0; i < text.len; i++)
	{
		char c = text[i];
	}
	return true;
}

struct ContractLexer
{
	int token;
}`)

	assert.False(t, tree.RootNode().HasError(), tree.RootNode().String())
}

// TestParser_acceptsNamedArrayTypeSizeAndSubscriptExpression keeps the
// byte-preserving named-array-size normalizer scoped to type suffixes. Generated
// bindings can declare constant-sized array types, but ordinary expression
// subscripts in the same file must remain intact.
func TestParser_acceptsNamedArrayTypeSizeAndSubscriptExpression(t *testing.T) {
	tree := GetParsedTreeFromString(`module bindings;

const usz IDSIZE = 4;

struct Name
{
	char[IDSIZE] text;
}

fn char get(Name* name, usz index)
{
	return name.text[index];
}`)

	assert.False(t, tree.RootNode().HasError(), tree.RootNode().String())
}
