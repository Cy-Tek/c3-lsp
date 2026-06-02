package server

import (
	"github.com/pherrymason/c3-lsp/pkg/fs"
	"github.com/pherrymason/c3-lsp/pkg/option"
	"github.com/pherrymason/c3-lsp/pkg/symbols"
	protocol "github.com/tliron/glsp/protocol_3_16"
)

// symbolLocation builds the jump target shared by definition, declaration, and
// workspace symbol responses.
//
// The URI conversion expands stdlib placeholders when the server knows the
// configured stdlib path. The range points at the identifier rather than the
// full declaration body so every symbol picker and navigation request lands on
// the same useful source position.
func symbolLocation(symbol symbols.Indexable, stdlibPath option.Option[string]) protocol.Location {
	return protocol.Location{
		URI:   fs.ConvertPathToURI(symbol.GetDocumentURI(), stdlibPath),
		Range: symbol.GetIdRange().ToLSP(),
	}
}
