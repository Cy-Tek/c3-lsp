package server

import (
	"testing"

	"github.com/pherrymason/c3-lsp/internal/lsp/project_state"
	"github.com/pherrymason/c3-lsp/pkg/document"
	"github.com/pherrymason/c3-lsp/pkg/option"
	"github.com/pherrymason/c3-lsp/pkg/parser"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/tliron/commonlog"
	protocol "github.com/tliron/glsp/protocol_3_16"
)

func TestDocumentSymbolsForDocumentIncludesModulesChildrenAndNestedScopes(t *testing.T) {
	state := newSymbolTestState(t)
	registerSymbolTestDoc(t, state, "app.c3", `module app;

int version = 1;
struct Window
{
	int width;
}

fn void main()
{
	int local_count = 1;
}`)

	documentSymbols := documentSymbolsForDocument(state, "app.c3")

	require.Len(t, documentSymbols, 1)
	module := documentSymbols[0]
	assert.Equal(t, "app", module.Name)
	assert.Equal(t, protocol.SymbolKindModule, module.Kind)
	assert.Equal(t, []string{"version", "Window", "main"}, documentSymbolNames(module.Children))
	assert.Equal(t, protocol.SymbolKindFunction, findDocumentSymbol(t, module.Children, "main").Kind)
	assert.Contains(t, documentSymbolNames(findDocumentSymbol(t, module.Children, "Window").Children), "width")
}

func TestDocumentSymbolsForDocumentOrdersChildrenBySourcePositionAcrossSymbolKinds(t *testing.T) {
	state := newSymbolTestState(t)
	registerSymbolTestDoc(t, state, "app.c3", `module app;

fn void main()
{
}

struct Window
{
	int width;
}`)

	documentSymbols := documentSymbolsForDocument(state, "app.c3")

	require.Len(t, documentSymbols, 1)
	assert.Equal(t, []string{"main", "Window"}, documentSymbolNames(documentSymbols[0].Children))
}

func TestDocumentSymbolsForDocumentReturnsEmptyForUnknownDocument(t *testing.T) {
	state := newSymbolTestState(t)

	assert.Empty(t, documentSymbolsForDocument(state, "missing.c3"))
}

func TestRegisteredHandlersAdvertiseSymbolProviders(t *testing.T) {
	handler := protocol.Handler{}
	registerLanguageHandlers(&handler, &Server{})

	capabilities := handler.CreateServerCapabilities()

	assert.Equal(t, true, capabilities.DocumentSymbolProvider)
	assert.Equal(t, true, capabilities.WorkspaceSymbolProvider)
	assert.Equal(t, true, capabilities.ReferencesProvider)
}

// documentSymbolNames extracts symbol names for order-sensitive assertions.
func documentSymbolNames(symbols []protocol.DocumentSymbol) []string {
	names := make([]string, 0, len(symbols))
	for _, symbol := range symbols {
		names = append(names, symbol.Name)
	}

	return names
}

// findDocumentSymbol returns a named symbol from a sibling list.
func findDocumentSymbol(t *testing.T, symbols []protocol.DocumentSymbol, name string) protocol.DocumentSymbol {
	t.Helper()

	for _, symbol := range symbols {
		if symbol.Name == name {
			return symbol
		}
	}

	require.Failf(t, "missing document symbol", "expected %q in %#v", name, symbols)
	return protocol.DocumentSymbol{}
}

// newSymbolTestState creates ProjectState without stdlib loading.
func newSymbolTestState(t *testing.T) *project_state.ProjectState {
	t.Helper()

	logger := commonlog.MockLogger{}
	state := project_state.NewProjectState(logger, option.Some("dummy"), false)

	return &state
}

// registerSymbolTestDoc parses and indexes one in-memory C3 document.
func registerSymbolTestDoc(t *testing.T, state *project_state.ProjectState, docID string, source string) {
	t.Helper()

	logger := commonlog.MockLogger{}
	parser := parser.NewParser(logger)
	doc := document.NewDocument(docID, source)
	state.RefreshDocumentIdentifiers(&doc, &parser)
}
