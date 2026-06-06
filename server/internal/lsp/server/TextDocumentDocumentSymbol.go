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
// stable LSP DocumentSymbol tree.
//
// ProjectState.GetUnitModulesByDoc returns a zero-value UnitModules for missing
// documents, so this helper reads through GetAllUnitModules and only traverses
// a document after confirming it is present.
func documentSymbolsForDocument(state *project_state.ProjectState, docID string) []protocol.DocumentSymbol {
	unitModules, exists := state.GetAllUnitModules()[docID]
	if !exists {
		return []protocol.DocumentSymbol{}
	}

	modules := symbols.SortModulesByRange(unitModules.Modules())
	documentSymbols := make([]protocol.DocumentSymbol, 0, len(modules))
	for _, module := range modules {
		documentSymbols = append(documentSymbols, lsp_protocol.DocumentSymbolFromIndexable(module))
	}

	return documentSymbols
}
