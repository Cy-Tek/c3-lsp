package server

import (
	"slices"
	"strings"

	"github.com/pherrymason/c3-lsp/internal/lsp/project_state"
	lsp_protocol "github.com/pherrymason/c3-lsp/internal/lsp/protocol"
	"github.com/pherrymason/c3-lsp/pkg/fs"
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
	for _, symbol := range workspaceIndexables(state) {
		if !workspaceSymbolMatchesQuery(symbol, query) {
			continue
		}

		info := lsp_protocol.SymbolInformationFromIndexable(symbol)
		info.Location.URI = protocol.DocumentUri(fs.ConvertPathToURI(symbol.GetDocumentURI(), stdlibPath))
		infos = append(infos, info)
	}

	return infos
}

// workspaceIndexables flattens all indexed project documents in stable order.
func workspaceIndexables(state *project_state.ProjectState) []symbols.Indexable {
	allModules := state.GetAllUnitModules()
	docIDs := make([]string, 0, len(allModules))
	for docID := range allModules {
		docIDs = append(docIDs, docID)
	}
	slices.Sort(docIDs)

	var indexables []symbols.Indexable
	for _, docID := range docIDs {
		modules := append([]*symbols.Module(nil), allModules[docID].Modules()...)
		slices.SortFunc(modules, func(a *symbols.Module, b *symbols.Module) int {
			return compareSymbolRanges(a.GetDocumentRange(), b.GetDocumentRange())
		})

		for _, module := range modules {
			indexables = append(indexables, workspaceIndexablesFromModule(module)...)
		}
	}

	return indexables
}

// workspaceIndexablesFromModule returns module-level searchable symbols.
func workspaceIndexablesFromModule(module *symbols.Module) []symbols.Indexable {
	indexables := []symbols.Indexable{module}
	for _, child := range sortedIndexables(module.Children()) {
		indexables = append(indexables, workspaceIndexablesFromTopLevel(child)...)
	}
	for _, nestedScope := range sortedIndexables(module.NestedScopes()) {
		indexables = append(indexables, nestedScope)
	}

	return indexables
}

// workspaceIndexablesFromTopLevel includes descendants of type-like top-level
// symbols, while deliberately not traversing function-local scopes.
func workspaceIndexablesFromTopLevel(symbol symbols.Indexable) []symbols.Indexable {
	indexables := []symbols.Indexable{symbol}
	for _, child := range sortedIndexables(symbol.Children()) {
		indexables = append(indexables, workspaceIndexablesFromTopLevel(child)...)
	}

	return indexables
}

// sortedIndexables orders sibling symbols by source position for stable picker
// output and deterministic tests.
func sortedIndexables(indexables []symbols.Indexable) []symbols.Indexable {
	sorted := append([]symbols.Indexable(nil), indexables...)
	slices.SortFunc(sorted, func(a symbols.Indexable, b symbols.Indexable) int {
		return compareSymbolRanges(a.GetDocumentRange(), b.GetDocumentRange())
	})

	return sorted
}

// workspaceSymbolMatchesQuery reports whether symbol should appear for query.
func workspaceSymbolMatchesQuery(symbol symbols.Indexable, query string) bool {
	if query == "" {
		return true
	}

	return strings.Contains(strings.ToLower(symbol.GetName()), query) ||
		strings.Contains(strings.ToLower(symbol.GetFQN()), query) ||
		strings.Contains(strings.ToLower(symbol.GetModuleString()), query)
}
