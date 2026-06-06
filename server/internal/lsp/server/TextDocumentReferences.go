package server

import (
	"github.com/pherrymason/c3-lsp/pkg/fs"
	"github.com/pherrymason/c3-lsp/pkg/symbols"
	"github.com/pherrymason/c3-lsp/pkg/utils"
	"github.com/tliron/glsp"
	protocol "github.com/tliron/glsp/protocol_3_16"
)

// TextDocumentReferences handles LSP find-references requests.
func (h *Server) TextDocumentReferences(context *glsp.Context, params *protocol.ReferenceParams) ([]protocol.Location, error) {
	unlockState := h.state.LockRead()
	defer unlockState()

	references := h.search.FindReferencesInWorkspace(
		utils.NormalizePath(params.TextDocument.URI),
		symbols.NewPositionFromLSPPosition(params.Position),
		params.Context.IncludeDeclaration,
		h.state,
	)

	locations := make([]protocol.Location, 0, len(references))
	for _, reference := range references {
		locations = append(locations, protocol.Location{
			URI:   fs.ConvertPathToURI(reference.DocID, h.options.C3.StdlibPath),
			Range: reference.Range.ToLSP(),
		})
	}

	return locations, nil
}
