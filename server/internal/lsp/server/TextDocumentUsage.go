package server

import (
	"fmt"
	"unicode"
	"unicode/utf8"

	"github.com/pherrymason/c3-lsp/pkg/c3"
	"github.com/pherrymason/c3-lsp/pkg/fs"
	"github.com/pherrymason/c3-lsp/pkg/symbols"
	"github.com/pherrymason/c3-lsp/pkg/utils"
	"github.com/tliron/glsp"
	protocol "github.com/tliron/glsp/protocol_3_16"
)

// TextDocumentDocumentHighlight handles document-local symbol highlighting.
func (h *Server) TextDocumentDocumentHighlight(context *glsp.Context, params *protocol.DocumentHighlightParams) ([]protocol.DocumentHighlight, error) {
	unlockState := h.state.LockRead()
	defer unlockState()

	docID := utils.NormalizePath(params.TextDocument.URI)
	references := h.search.FindReferencesInWorkspace(
		docID,
		symbols.NewPositionFromLSPPosition(params.Position),
		true,
		h.state,
	)

	highlights := make([]protocol.DocumentHighlight, 0)
	for _, reference := range references {
		if reference.DocID != docID {
			continue
		}
		highlights = append(highlights, protocol.DocumentHighlight{
			Range: reference.Range.ToLSP(),
		})
	}

	return highlights, nil
}

// TextDocumentPrepareRename validates that the cursor target can be renamed.
func (h *Server) TextDocumentPrepareRename(context *glsp.Context, params *protocol.PrepareRenameParams) (any, error) {
	unlockState := h.state.LockRead()
	defer unlockState()

	docID := utils.NormalizePath(params.TextDocument.URI)
	position := symbols.NewPositionFromLSPPosition(params.Position)
	symbolOption := h.search.FindSymbolDeclarationInWorkspace(docID, position, h.state)
	if symbolOption.IsNone() {
		return nil, nil
	}

	symbol := symbolOption.Get()
	if !symbol.HasSourceCode() || symbol.GetKind() == protocol.CompletionItemKindModule {
		return nil, nil
	}

	return protocol.RangeWithPlaceholder{
		Range:       symbol.GetIdRange().ToLSP(),
		Placeholder: symbol.GetName(),
	}, nil
}

// TextDocumentRename returns a workspace edit for all resolved references.
func (h *Server) TextDocumentRename(context *glsp.Context, params *protocol.RenameParams) (*protocol.WorkspaceEdit, error) {
	if err := validateC3RenameIdentifier(params.NewName); err != nil {
		return nil, err
	}

	unlockState := h.state.LockRead()
	defer unlockState()

	docID := utils.NormalizePath(params.TextDocument.URI)
	position := symbols.NewPositionFromLSPPosition(params.Position)
	symbolOption := h.search.FindSymbolDeclarationInWorkspace(docID, position, h.state)
	if symbolOption.IsNone() {
		return nil, nil
	}

	symbol := symbolOption.Get()
	if !symbol.HasSourceCode() || symbol.GetKind() == protocol.CompletionItemKindModule {
		return nil, nil
	}

	references := h.search.FindReferencesInWorkspace(docID, position, true, h.state)
	edit := &protocol.WorkspaceEdit{
		Changes: make(map[protocol.DocumentUri][]protocol.TextEdit),
	}
	for _, reference := range references {
		uri := fs.ConvertPathToURI(reference.DocID, h.options.C3.StdlibPath)
		edit.Changes[uri] = append(edit.Changes[uri], protocol.TextEdit{
			Range:   reference.Range.ToLSP(),
			NewText: params.NewName,
		})
	}

	return edit, nil
}

func validateC3RenameIdentifier(name string) error {
	if name == "" {
		return fmt.Errorf("rename target cannot be empty")
	}
	if c3.IsLanguageKeyword(name) {
		return fmt.Errorf("rename target %q is a C3 keyword", name)
	}

	first, size := utf8.DecodeRuneInString(name)
	if first == utf8.RuneError && size == 0 {
		return fmt.Errorf("rename target cannot be empty")
	}
	if !isC3RenameIdentifierStart(first) {
		return fmt.Errorf("rename target %q is not a C3 identifier", name)
	}

	for _, r := range name[size:] {
		if !isC3RenameIdentifierPart(r) {
			return fmt.Errorf("rename target %q is not a C3 identifier", name)
		}
	}

	return nil
}

func isC3RenameIdentifierStart(r rune) bool {
	return unicode.IsLetter(r) || r == '_'
}

func isC3RenameIdentifierPart(r rune) bool {
	return isC3RenameIdentifierStart(r) || unicode.IsDigit(r)
}
