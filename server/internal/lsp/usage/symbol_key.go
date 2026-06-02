package usage

import (
	"github.com/pherrymason/c3-lsp/pkg/symbols"
	protocol "github.com/tliron/glsp/protocol_3_16"
)

// SymbolKey is the stable identity used by the usage index to group
// occurrences that resolve to the same declaration.
//
// The key intentionally mirrors the data that is stable in today's symbol
// model: completion kind, display name, module, document URI, and identifier
// range. That is stricter than name-based matching, so same-name locals,
// members, globals, and cross-module declarations do not collide.
type SymbolKey struct {
	Kind        protocol.CompletionItemKind
	Name        string
	Module      string
	DocumentURI string
	IDRange     symbols.Range
}

// SymbolKeyFromIndexable derives a usage-index key from an indexed symbol.
//
// A future compiler-grade symbol id can replace this helper without changing
// the usage index's public lookup contract.
func SymbolKeyFromIndexable(symbol symbols.Indexable) SymbolKey {
	return SymbolKey{
		Kind:        symbol.GetKind(),
		Name:        symbol.GetName(),
		Module:      symbol.GetModuleString(),
		DocumentURI: symbol.GetDocumentURI(),
		IDRange:     symbol.GetIdRange(),
	}
}
