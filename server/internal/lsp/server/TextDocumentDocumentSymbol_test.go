package server

import (
	"testing"

	"github.com/pherrymason/c3-lsp/internal/lsp/project_state"
	"github.com/pherrymason/c3-lsp/pkg/document"
	"github.com/pherrymason/c3-lsp/pkg/option"
	"github.com/pherrymason/c3-lsp/pkg/parser"
	"github.com/stretchr/testify/assert"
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

fn void main(int argc)
{
	int local_count = 1;
}`)

	documentSymbols := documentSymbolsForDocument(state, "app.c3")

	assert.Equal(t, []string{"app", "version", "Window", "width", "main", "argc", "local_count"}, documentSymbolNames(documentSymbols))
	assertSymbolContainer(t, documentSymbols, "app", protocol.SymbolKindModule, nil)
	assertSymbolContainer(t, documentSymbols, "version", protocol.SymbolKindVariable, stringPtr("app"))
	assertSymbolContainer(t, documentSymbols, "Window", protocol.SymbolKindStruct, stringPtr("app"))
	assertSymbolContainer(t, documentSymbols, "width", protocol.SymbolKindField, stringPtr("Window"))
	assertSymbolContainer(t, documentSymbols, "main", protocol.SymbolKindFunction, stringPtr("app"))
	assertSymbolContainer(t, documentSymbols, "argc", protocol.SymbolKindVariable, stringPtr("main"))
	assertSymbolContainer(t, documentSymbols, "local_count", protocol.SymbolKindVariable, stringPtr("main"))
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

	assert.Equal(t, []string{"app", "main", "Window", "width"}, documentSymbolNames(documentSymbols))
}

func TestDocumentSymbolsForDocumentAddsMethodContainers(t *testing.T) {
	state := newSymbolTestState(t)
	registerSymbolTestDoc(t, state, "app.c3", `module app;

struct Registry
{
	int num_entities;
}

fn void Registry.init(&self, int allocator)
{
	int local_count = 1;
}

macro void Registry.remove_component(&self)
{
}

macro void inspect_registry()
{
}`)

	documentSymbols := documentSymbolsForDocument(state, "app.c3")

	assertSymbolContainer(t, documentSymbols, "Registry.init", protocol.SymbolKindMethod, stringPtr("Registry"))
	assertSymbolContainer(t, documentSymbols, "Registry.remove_component", protocol.SymbolKindMethod, stringPtr("Registry"))
	assertSymbolContainer(t, documentSymbols, "inspect_registry", protocol.SymbolKindFunction, stringPtr("app"))
	assertSymbolContainer(t, documentSymbols, "self", protocol.SymbolKindVariable, stringPtr("Registry.init"))
	assertSymbolContainer(t, documentSymbols, "allocator", protocol.SymbolKindVariable, stringPtr("Registry.init"))
	assertSymbolContainer(t, documentSymbols, "local_count", protocol.SymbolKindVariable, stringPtr("Registry.init"))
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
func documentSymbolNames(symbols []protocol.SymbolInformation) []string {
	names := make([]string, 0, len(symbols))
	for _, symbol := range symbols {
		names = append(names, symbol.Name)
	}

	return names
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
