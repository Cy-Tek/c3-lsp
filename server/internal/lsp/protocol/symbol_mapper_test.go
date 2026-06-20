package protocol

import (
	"testing"

	c3symbols "github.com/pherrymason/c3-lsp/pkg/symbols"
	"github.com/stretchr/testify/assert"
	lsp "github.com/tliron/glsp/protocol_3_16"
)

func TestSymbolKindFromCompletionItemKindMapsExplicitProtocolKinds(t *testing.T) {
	tests := []struct {
		name string
		from lsp.CompletionItemKind
		to   lsp.SymbolKind
	}{
		{name: "module", from: lsp.CompletionItemKindModule, to: lsp.SymbolKindModule},
		{name: "function", from: lsp.CompletionItemKindFunction, to: lsp.SymbolKindFunction},
		{name: "method", from: lsp.CompletionItemKindMethod, to: lsp.SymbolKindMethod},
		{name: "variable", from: lsp.CompletionItemKindVariable, to: lsp.SymbolKindVariable},
		{name: "constant", from: lsp.CompletionItemKindConstant, to: lsp.SymbolKindConstant},
		{name: "enum", from: lsp.CompletionItemKindEnum, to: lsp.SymbolKindEnum},
		{name: "enum member", from: lsp.CompletionItemKindEnumMember, to: lsp.SymbolKindEnumMember},
		{name: "field", from: lsp.CompletionItemKindField, to: lsp.SymbolKindField},
		{name: "struct", from: lsp.CompletionItemKindStruct, to: lsp.SymbolKindStruct},
		{name: "interface", from: lsp.CompletionItemKindInterface, to: lsp.SymbolKindInterface},
		{name: "type parameter", from: lsp.CompletionItemKindTypeParameter, to: lsp.SymbolKindTypeParameter},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			assert.Equal(t, test.to, SymbolKindFromCompletionItemKind(test.from))
		})
	}
}

func TestDocumentSymbolFromIndexableUsesDocumentAndIdentifierRanges(t *testing.T) {
	symbol := testIndexable(
		"Color",
		lsp.CompletionItemKindEnum,
		c3symbols.NewRange(2, 0, 6, 1),
		c3symbols.NewRange(2, 5, 2, 10),
	)

	documentSymbol := DocumentSymbolFromIndexable(symbol)

	assert.Equal(t, "Color", documentSymbol.Name)
	assert.Equal(t, lsp.SymbolKindEnum, documentSymbol.Kind)
	assert.Equal(t, symbol.GetDocumentRange().ToLSP(), documentSymbol.Range)
	assert.Equal(t, symbol.GetIdRange().ToLSP(), documentSymbol.SelectionRange)
}

func TestDocumentSymbolFromIndexableRecursivelyIncludesChildrenAndNestedScopes(t *testing.T) {
	module := testIndexable(
		"app",
		lsp.CompletionItemKindModule,
		c3symbols.NewRange(0, 0, 20, 0),
		c3symbols.NewRange(0, 7, 0, 10),
	)
	child := testIndexable(
		"Color",
		lsp.CompletionItemKindEnum,
		c3symbols.NewRange(2, 0, 6, 1),
		c3symbols.NewRange(2, 5, 2, 10),
	)
	nestedScope := testIndexable(
		"init",
		lsp.CompletionItemKindFunction,
		c3symbols.NewRange(8, 0, 15, 1),
		c3symbols.NewRange(8, 3, 8, 7),
	)
	nestedChild := testIndexable(
		"count",
		lsp.CompletionItemKindVariable,
		c3symbols.NewRange(9, 1, 9, 15),
		c3symbols.NewRange(9, 5, 9, 10),
	)
	module.Insert(child)
	module.InsertNestedScope(nestedScope)
	nestedScope.Insert(nestedChild)

	documentSymbol := DocumentSymbolFromIndexable(module)

	assert.Equal(t, []lsp.DocumentSymbol{
		{
			Name:           "Color",
			Kind:           lsp.SymbolKindEnum,
			Range:          child.GetDocumentRange().ToLSP(),
			SelectionRange: child.GetIdRange().ToLSP(),
		},
		{
			Name:           "init",
			Kind:           lsp.SymbolKindFunction,
			Range:          nestedScope.GetDocumentRange().ToLSP(),
			SelectionRange: nestedScope.GetIdRange().ToLSP(),
			Children: []lsp.DocumentSymbol{
				{
					Name:           "count",
					Kind:           lsp.SymbolKindVariable,
					Range:          nestedChild.GetDocumentRange().ToLSP(),
					SelectionRange: nestedChild.GetIdRange().ToLSP(),
				},
			},
		},
	}, documentSymbol.Children)
}

func TestSymbolInformationFromIndexableUsesIdentifierLocationRange(t *testing.T) {
	symbol := testIndexable(
		"version",
		lsp.CompletionItemKindConstant,
		c3symbols.NewRange(4, 0, 4, 22),
		c3symbols.NewRange(4, 6, 4, 13),
	)

	info := SymbolInformationFromIndexable(symbol)

	assert.Equal(t, "version", info.Name)
	assert.Equal(t, lsp.SymbolKindConstant, info.Kind)
	assert.Equal(t, lsp.DocumentUri(symbol.GetDocumentURI()), info.Location.URI)
	assert.Equal(t, symbol.GetIdRange().ToLSP(), info.Location.Range)
	assert.Nil(t, info.ContainerName)
}

func TestSymbolInformationFromIndexableWithContainerAddsContainerName(t *testing.T) {
	symbol := testIndexable(
		"allocator",
		lsp.CompletionItemKindField,
		c3symbols.NewRange(6, 1, 6, 21),
		c3symbols.NewRange(6, 11, 6, 20),
	)

	info := SymbolInformationFromIndexableWithContainer(symbol, "Registry")

	if assert.NotNil(t, info.ContainerName) {
		assert.Equal(t, "Registry", *info.ContainerName)
	}
	assert.Equal(t, lsp.SymbolKindField, info.Kind)
	assert.Equal(t, symbol.GetIdRange().ToLSP(), info.Location.Range)
}

// testSymbol is a minimal Indexable implementation for protocol mapper tests.
type testSymbol struct {
	*c3symbols.BaseIndexable
}

// GetHoverInfo satisfies Indexable without adding hover behavior to tests.
func (s *testSymbol) GetHoverInfo() string {
	return ""
}

// GetCompletionDetail satisfies Indexable without adding detail behavior.
func (s *testSymbol) GetCompletionDetail() string {
	return ""
}

// testIndexable builds a synthetic symbol with explicit ranges and kind.
func testIndexable(name string, kind lsp.CompletionItemKind, docRange c3symbols.Range, idRange c3symbols.Range) *testSymbol {
	base := c3symbols.NewBaseIndexable(
		name,
		"app",
		"file:///project/app.c3",
		idRange,
		docRange,
		kind,
	)

	return &testSymbol{BaseIndexable: &base}
}
