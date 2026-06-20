package server

import (
	"github.com/pherrymason/c3-lsp/internal/lsp/project_state"
	lsp_protocol "github.com/pherrymason/c3-lsp/internal/lsp/protocol"
	"github.com/pherrymason/c3-lsp/pkg/symbols"
	"github.com/pherrymason/c3-lsp/pkg/utils"
	"github.com/tliron/glsp"
	protocol "github.com/tliron/glsp/protocol_3_16"
)

// TextDocumentDocumentSymbol handles LSP document outline requests.
//
// Aerial and other outline clients use this request to build a file-local tree.
// The server derives the tree from the parser's module hierarchy and returns
// modules as top-level document symbols.
func (h *Server) TextDocumentDocumentSymbol(context *glsp.Context, params *protocol.DocumentSymbolParams) (any, error) {
	unlockState := h.state.LockRead()
	defer unlockState()

	docID := utils.NormalizePath(params.TextDocument.URI)

	return documentSymbolsForDocument(h.state, docID), nil
}

// documentSymbolsForDocument converts the parsed modules for docID into a
// stable flat LSP SymbolInformation list.
//
// ProjectState.GetUnitModulesByDoc returns a zero-value UnitModules for missing
// documents, so this helper reads through GetAllUnitModules and only traverses
// a document after confirming it is present. The flat SymbolInformation form is
// used instead of hierarchical DocumentSymbol because only SymbolInformation
// carries LSP's containerName field.
func documentSymbolsForDocument(state *project_state.ProjectState, docID string) []protocol.SymbolInformation {
	unitModules, exists := state.GetAllUnitModules()[docID]
	if !exists {
		return []protocol.SymbolInformation{}
	}

	modules := symbols.SortModulesByRange(unitModules.Modules())
	documentSymbols := make([]protocol.SymbolInformation, 0, len(modules))
	for _, module := range modules {
		documentSymbols = append(documentSymbols, documentSymbolInformationFromIndexable(module, "")...)
	}

	return documentSymbols
}

// documentSymbolInformationFromIndexable flattens symbol and all of its logical
// children into SymbolInformation values while carrying the display container
// that LSP clients can show or filter by.
func documentSymbolInformationFromIndexable(symbol symbols.Indexable, containerName string) []protocol.SymbolInformation {
	symbolContainer := containerNameForSymbol(symbol, containerName)
	info := lsp_protocol.SymbolInformationFromIndexableWithContainer(symbol, symbolContainer)
	infos := []protocol.SymbolInformation{info}

	for _, child := range sortedSymbolChildren(symbol) {
		infos = append(infos, documentSymbolInformationFromIndexable(child, childContainerName(symbol))...)
	}

	return infos
}

// sortedSymbolChildren returns structural children plus nested scopes in source
// order so flat document symbols preserve the same outline order that the
// previous hierarchical DocumentSymbol response exposed.
func sortedSymbolChildren(symbol symbols.Indexable) []symbols.Indexable {
	children := make([]symbols.Indexable, 0, len(symbol.Children())+len(symbol.NestedScopes()))
	children = append(children, symbol.Children()...)
	children = append(children, symbol.NestedScopes()...)

	return symbols.SortIndexablesByRange(children)
}
