package server

import (
	"github.com/pherrymason/c3-lsp/pkg/symbols"
	"github.com/pherrymason/c3-lsp/pkg/utils"
	"github.com/tliron/glsp"
	protocol "github.com/tliron/glsp/protocol_3_16"
)

// Returns: Location | []Location | []LocationLink | nil
func (h *Server) TextDocumentDefinition(context *glsp.Context, params *protocol.DefinitionParams) (any, error) {
	unlockState := h.state.LockRead()
	defer unlockState()

	declarations := h.search.FindSymbolDeclarationsInWorkspace(
		utils.NormalizePath(params.TextDocument.URI),
		symbols.NewPositionFromLSPPosition(params.Position),
		h.state,
	)

	if len(declarations) == 0 {
		return nil, nil
	}

	locations := make([]protocol.Location, 0, len(declarations))
	for _, symbol := range declarations {
		if !symbol.HasSourceCode() && h.options.C3.StdlibPath.IsNone() {
			continue
		}

		locations = append(locations, symbolLocation(symbol, h.options.C3.StdlibPath))
	}

	if len(locations) == 0 {
		return nil, nil
	}
	if len(locations) == 1 {
		return locations[0], nil
	}

	return locations, nil
}
