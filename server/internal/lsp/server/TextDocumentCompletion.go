package server

import (
	ctx "github.com/pherrymason/c3-lsp/internal/lsp/context"
	"github.com/pherrymason/c3-lsp/pkg/utils"
	"github.com/tliron/glsp"
	protocol "github.com/tliron/glsp/protocol_3_16"
)

// TextDocumentCompletion returns C3 completions as an incomplete LSP completion
// list so clients re-query while the user keeps typing.
//
// C3 method labels include receiver context such as `Game.run`, while their
// replacement text is the bare member name `run`. Marking the list incomplete
// prevents clients from freezing an initial `game.` result and relying only on
// stale client-side filtering for later prefixes such as `game.ru`.
func (h *Server) TextDocumentCompletion(context *glsp.Context, params *protocol.CompletionParams) (any, error) {
	unlockState := h.state.LockRead()
	defer unlockState()

	cursorContext := ctx.BuildFromDocumentPosition(
		params.Position,
		utils.NormalizePath(params.TextDocument.URI),
		h.state,
	)
	if params.Context != nil && params.Context.TriggerCharacter != nil {
		cursorContext.CompletionTrigger = *params.Context.TriggerCharacter
	}

	suggestions := h.search.BuildCompletionList(
		cursorContext,
		h.state,
	)
	return protocol.CompletionList{
		IsIncomplete: true,
		Items:        suggestions,
	}, nil
}
