package server

import (
	"strings"

	ctx "github.com/pherrymason/c3-lsp/internal/lsp/context"
	"github.com/pherrymason/c3-lsp/pkg/utils"
	"github.com/tliron/glsp"
	protocol "github.com/tliron/glsp/protocol_3_16"
)

// zedModulePathCompletionLimit bounds very large empty explicit-module-path
// completion surfaces for Zed. Zed currently remains responsive for normal C3
// member lists, but rendering and filtering large unprefixed library modules
// such as `sdl::` is measurably slower than other tested clients. Prefix-typed
// requests remain uncapped so semantic narrowing still returns the full match
// set.
const zedModulePathCompletionLimit = 100

// TextDocumentCompletion returns C3 completions with a client-aware
// IsIncomplete policy so clients re-query when the server needs to preserve
// typed-prefix semantics or reduce an expensive unfiltered surface.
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
	sourceText := h.state.GetDocument(cursorContext.DocURI).SourceCode.Text
	suggestions, isIncomplete := h.completionListForClient(cursorContext, sourceText, suggestions)
	return protocol.CompletionList{
		IsIncomplete: isIncomplete,
		Items:        suggestions,
	}, nil
}

// completionListForClient applies LSP client presentation policy after the
// search layer has produced semantic suggestions. Keeping this at the server
// boundary preserves the shared completion architecture while handling clients
// whose UI cost differs for large unfiltered lists.
func (h *Server) completionListForClient(cursorContext ctx.CursorContext, source string, suggestions []protocol.CompletionItem) ([]protocol.CompletionItem, bool) {
	if suggestions == nil {
		suggestions = []protocol.CompletionItem{}
	}

	isIncomplete := completionListIsIncomplete(cursorContext, source)
	if h.shouldLimitZedModulePathCompletion(cursorContext, source, suggestions) {
		return suggestions[:zedModulePathCompletionLimit], true
	}

	return suggestions, isIncomplete
}

// shouldLimitZedModulePathCompletion reports whether the current response is a
// large empty explicit-module-path completion list for Zed. Once the user types
// any member prefix after `::`, the server returns the full filtered list.
func (h *Server) shouldLimitZedModulePathCompletion(cursorContext ctx.CursorContext, source string, suggestions []protocol.CompletionItem) bool {
	if !strings.EqualFold(h.clientName, "zed") {
		return false
	}
	if len(suggestions) <= zedModulePathCompletionLimit {
		return false
	}

	modulePathContext, ok := explicitModulePathCompletionAt(source, cursorContext.Position.IndexIn(source))
	return ok && modulePathContext.prefix == ""
}

// completionListIsIncomplete reports whether the client should re-query the
// server as the user keeps typing in the current completion context.
//
// Receiver/member completion intentionally remains incomplete because method
// labels can include receiver context while their edits insert only the member
// name. Explicit module-path completion, such as `sdl::`, is complete for
// clients that handle large namespace surfaces efficiently; client-specific
// response shaping can still mark a bounded list incomplete when the UI needs
// server-side narrowing for the next typed prefix.
func completionListIsIncomplete(cursorContext ctx.CursorContext, source string) bool {
	_, completesExplicitModulePath := explicitModulePathCompletionAt(source, cursorContext.Position.IndexIn(source))
	return !completesExplicitModulePath
}

// explicitModulePathCompletion describes the module-resolution token
// immediately before the cursor.
type explicitModulePathCompletion struct {
	prefix string
}

// explicitModulePathCompletionAt detects a C3 module-resolution token
// containing `::` immediately before the completion cursor and reports the
// member prefix after the final separator.
func explicitModulePathCompletionAt(source string, cursorOffset int) (explicitModulePathCompletion, bool) {
	if cursorOffset < 0 || cursorOffset > len(source) {
		return explicitModulePathCompletion{}, false
	}

	tokenStart := cursorOffset
	for tokenStart > 0 && isModulePathTokenByte(source[tokenStart-1]) {
		tokenStart--
	}

	token := source[tokenStart:cursorOffset]
	lastSeparator := strings.LastIndex(token, "::")
	if lastSeparator == -1 {
		return explicitModulePathCompletion{}, false
	}

	return explicitModulePathCompletion{prefix: token[lastSeparator+2:]}, true
}

// isModulePathTokenByte reports bytes allowed in a partially typed C3 module
// path or member name.
func isModulePathTokenByte(ch byte) bool {
	return ch == ':' || ch == '_' ||
		(ch >= 'a' && ch <= 'z') ||
		(ch >= 'A' && ch <= 'Z') ||
		(ch >= '0' && ch <= '9')
}
