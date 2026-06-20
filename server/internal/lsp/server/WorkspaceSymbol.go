package server

import (
	"slices"
	"strings"

	"github.com/pherrymason/c3-lsp/internal/lsp/project_state"
	lsp_protocol "github.com/pherrymason/c3-lsp/internal/lsp/protocol"
	"github.com/pherrymason/c3-lsp/pkg/option"
	"github.com/pherrymason/c3-lsp/pkg/symbols"
	"github.com/tliron/glsp"
	protocol "github.com/tliron/glsp/protocol_3_16"
)

// WorkspaceSymbol handles LSP workspace symbol search requests.
//
// The search is intentionally backed by the authoritative ProjectState symbol
// table instead of the existing FQN trie because the trie currently omits some
// declarations that are useful in symbol pickers.
func (h *Server) WorkspaceSymbol(context *glsp.Context, params *protocol.WorkspaceSymbolParams) ([]protocol.SymbolInformation, error) {
	unlockState := h.state.LockRead()
	defer unlockState()

	return workspaceSymbolsForQuery(h.state, params.Query, h.options.C3.StdlibPath), nil
}

// workspaceSymbolsForQuery returns a deterministic flat symbol list matching
// query across the indexed workspace.
//
// Matching is case-insensitive and checks the simple name, full qualified name,
// and containing module path. Modules, top-level declarations, type members,
// and functions are included; local variables inside functions are omitted so
// workspace symbol pickers remain project-oriented rather than cursor-scope
// oriented.
func workspaceSymbolsForQuery(state *project_state.ProjectState, query string, stdlibPath option.Option[string]) []protocol.SymbolInformation {
	query = strings.ToLower(query)

	var infos []protocol.SymbolInformation
	for _, candidate := range workspaceIndexables(state) {
		if !workspaceSymbolMatchesQuery(candidate, query) {
			continue
		}

		info := lsp_protocol.SymbolInformationFromIndexableWithContainer(candidate.symbol, candidate.containerName)
		info.Location = symbolLocation(candidate.symbol, stdlibPath)
		infos = append(infos, info)
	}

	return infos
}

// workspaceSymbolCandidate pairs a searchable workspace symbol with the
// display scope that should be sent as LSP SymbolInformation.containerName.
// Workspace traversal carries this context explicitly because local child
// symbols such as fields and enum members only store their module, not their
// structural owner.
type workspaceSymbolCandidate struct {
	symbol        symbols.Indexable
	containerName string
}

// workspaceIndexables flattens all indexed project documents in stable order.
func workspaceIndexables(state *project_state.ProjectState) []workspaceSymbolCandidate {
	allModules := state.GetAllUnitModules()
	docIDs := make([]string, 0, len(allModules))
	for docID := range allModules {
		docIDs = append(docIDs, docID)
	}
	slices.Sort(docIDs)

	var indexables []workspaceSymbolCandidate
	for _, docID := range docIDs {
		for _, module := range symbols.SortModulesByRange(allModules[docID].Modules()) {
			indexables = append(indexables, workspaceIndexablesFromModule(module)...)
		}
	}

	return indexables
}

// workspaceIndexablesFromModule returns module-level searchable symbols.
func workspaceIndexablesFromModule(module *symbols.Module) []workspaceSymbolCandidate {
	indexables := []workspaceSymbolCandidate{{symbol: module}}
	for _, child := range sortedIndexables(module.Children()) {
		indexables = append(indexables, workspaceIndexablesFromTopLevel(child, module.GetName())...)
	}
	for _, nestedScope := range sortedIndexables(module.NestedScopes()) {
		indexables = append(indexables, workspaceSymbolCandidate{
			symbol:        nestedScope,
			containerName: containerNameForSymbol(nestedScope, module.GetName()),
		})
	}

	return indexables
}

// workspaceIndexablesFromTopLevel includes descendants of type-like top-level
// symbols, while deliberately not traversing function-local scopes.
func workspaceIndexablesFromTopLevel(symbol symbols.Indexable, containerName string) []workspaceSymbolCandidate {
	symbolContainer := containerNameForSymbol(symbol, containerName)
	indexables := []workspaceSymbolCandidate{{
		symbol:        symbol,
		containerName: symbolContainer,
	}}
	for _, child := range sortedIndexables(symbol.Children()) {
		indexables = append(indexables, workspaceIndexablesFromTopLevel(child, childContainerName(symbol))...)
	}

	return indexables
}

// sortedIndexables orders sibling symbols by source position for stable picker
// output and deterministic tests.
func sortedIndexables(indexables []symbols.Indexable) []symbols.Indexable {
	return symbols.SortIndexablesByRange(indexables)
}

// workspaceSymbolMatchesQuery reports whether symbol should appear for query.
func workspaceSymbolMatchesQuery(candidate workspaceSymbolCandidate, query string) bool {
	if query == "" {
		return true
	}

	symbol := candidate.symbol
	return strings.Contains(strings.ToLower(symbol.GetName()), query) ||
		strings.Contains(strings.ToLower(symbol.GetFQN()), query) ||
		strings.Contains(strings.ToLower(symbol.GetModuleString()), query) ||
		strings.Contains(strings.ToLower(candidate.containerName), query)
}

// containerNameForSymbol returns the LSP display container for symbol when its
// parent traversal scope is parentContainer. Receiver-bound functions are
// displayed under their receiver type or alias; ordinary symbols inherit the
// container carried by traversal.
func containerNameForSymbol(symbol symbols.Indexable, parentContainer string) string {
	if function, ok := symbol.(*symbols.Function); ok && function.GetTypeIdentifier() != "" {
		return function.GetTypeIdentifier()
	}

	return parentContainer
}

// childContainerName returns the display scope to use for direct children of
// symbol. Function children are parameters and locals, so their container is
// the callable display name. Type-like children use the symbol's own simple
// display name.
func childContainerName(symbol symbols.Indexable) string {
	return symbol.GetName()
}
