package protocol

import (
	"github.com/pherrymason/c3-lsp/pkg/symbols"
	lsp "github.com/tliron/glsp/protocol_3_16"
)

// SymbolKindFromCompletionItemKind maps C3's completion-oriented symbol kind
// into the distinct LSP document/workspace symbol kind namespace.
//
// CompletionItemKind and SymbolKind use different numeric assignments in the
// protocol, so every known completion kind is translated explicitly. Completion
// kinds that do not have a precise SymbolKind equivalent are mapped to the
// closest stable presentation kind instead of falling through to an enum cast.
func SymbolKindFromCompletionItemKind(kind lsp.CompletionItemKind) lsp.SymbolKind {
	switch kind {
	case lsp.CompletionItemKindText:
		return lsp.SymbolKindString
	case lsp.CompletionItemKindMethod:
		return lsp.SymbolKindMethod
	case lsp.CompletionItemKindFunction:
		return lsp.SymbolKindFunction
	case lsp.CompletionItemKindConstructor:
		return lsp.SymbolKindConstructor
	case lsp.CompletionItemKindField:
		return lsp.SymbolKindField
	case lsp.CompletionItemKindVariable:
		return lsp.SymbolKindVariable
	case lsp.CompletionItemKindClass:
		return lsp.SymbolKindClass
	case lsp.CompletionItemKindInterface:
		return lsp.SymbolKindInterface
	case lsp.CompletionItemKindModule:
		return lsp.SymbolKindModule
	case lsp.CompletionItemKindProperty:
		return lsp.SymbolKindProperty
	case lsp.CompletionItemKindUnit:
		return lsp.SymbolKindNumber
	case lsp.CompletionItemKindValue:
		return lsp.SymbolKindObject
	case lsp.CompletionItemKindEnum:
		return lsp.SymbolKindEnum
	case lsp.CompletionItemKindKeyword:
		return lsp.SymbolKindKey
	case lsp.CompletionItemKindSnippet:
		return lsp.SymbolKindString
	case lsp.CompletionItemKindColor:
		return lsp.SymbolKindObject
	case lsp.CompletionItemKindFile:
		return lsp.SymbolKindFile
	case lsp.CompletionItemKindReference:
		return lsp.SymbolKindObject
	case lsp.CompletionItemKindFolder:
		return lsp.SymbolKindPackage
	case lsp.CompletionItemKindEnumMember:
		return lsp.SymbolKindEnumMember
	case lsp.CompletionItemKindConstant:
		return lsp.SymbolKindConstant
	case lsp.CompletionItemKindStruct:
		return lsp.SymbolKindStruct
	case lsp.CompletionItemKindEvent:
		return lsp.SymbolKindEvent
	case lsp.CompletionItemKindOperator:
		return lsp.SymbolKindOperator
	case lsp.CompletionItemKindTypeParameter:
		return lsp.SymbolKindTypeParameter
	default:
		return lsp.SymbolKindVariable
	}
}

// DocumentSymbolFromIndexable converts one C3 indexable symbol into a
// hierarchical LSP DocumentSymbol.
//
// The enclosing document range comes from GetDocumentRange().ToLSP(), while the
// selection range comes from GetIdRange().ToLSP(). Children and nested scopes
// are both traversed recursively so clients that consume document symbols see
// module members, type members, and function-local scopes in one hierarchy.
func DocumentSymbolFromIndexable(symbol symbols.Indexable) lsp.DocumentSymbol {
	return lsp.DocumentSymbol{
		Name:           symbol.GetName(),
		Kind:           SymbolKindFromCompletionItemKind(symbol.GetKind()),
		Range:          symbol.GetDocumentRange().ToLSP(),
		SelectionRange: symbol.GetIdRange().ToLSP(),
		Children:       documentSymbolsFromIndexables(symbolChildren(symbol)),
	}
}

// SymbolInformationFromIndexable converts one C3 indexable symbol into an LSP
// SymbolInformation value suitable for flat workspace/document symbol results.
//
// LSP SymbolInformation has no child field, so this function maps only the
// provided symbol. The location range intentionally uses GetIdRange().ToLSP()
// because symbol pickers should jump to the identifier, not the whole
// declaration body.
func SymbolInformationFromIndexable(symbol symbols.Indexable) lsp.SymbolInformation {
	return symbolInformationFromIndexable(symbol, nil)
}

// SymbolInformationFromIndexableWithContainer converts symbol into an LSP
// SymbolInformation and sets the display-only containerName field when
// containerName is non-empty. Callers are responsible for carrying the logical
// scope during traversal because many C3 child symbols do not store their owner
// directly.
func SymbolInformationFromIndexableWithContainer(symbol symbols.Indexable, containerName string) lsp.SymbolInformation {
	if containerName == "" {
		return SymbolInformationFromIndexable(symbol)
	}

	return symbolInformationFromIndexable(symbol, &containerName)
}

// documentSymbolsFromIndexables preserves source traversal order while mapping
// each child-like C3 symbol into a recursive LSP document symbol.
func documentSymbolsFromIndexables(indexables []symbols.Indexable) []lsp.DocumentSymbol {
	if len(indexables) == 0 {
		return nil
	}

	documentSymbols := make([]lsp.DocumentSymbol, 0, len(indexables))
	for _, indexable := range indexables {
		documentSymbols = append(documentSymbols, DocumentSymbolFromIndexable(indexable))
	}

	return documentSymbols
}

// symbolInformationFromIndexable applies the scalar fields shared by direct and
// recursive SymbolInformation conversions.
func symbolInformationFromIndexable(symbol symbols.Indexable, containerName *string) lsp.SymbolInformation {
	return lsp.SymbolInformation{
		Name: symbol.GetName(),
		Kind: SymbolKindFromCompletionItemKind(symbol.GetKind()),
		Location: lsp.Location{
			URI:   lsp.DocumentUri(symbol.GetDocumentURI()),
			Range: symbol.GetIdRange().ToLSP(),
		},
		ContainerName: containerName,
	}
}

// symbolChildren returns the complete logical child set for symbol display:
// structural children first, followed by nested scopes such as functions.
func symbolChildren(symbol symbols.Indexable) []symbols.Indexable {
	children := make([]symbols.Indexable, 0, len(symbol.Children())+len(symbol.NestedScopes()))
	children = append(children, symbol.Children()...)
	children = append(children, symbol.NestedScopes()...)

	return symbols.SortIndexablesByRange(children)
}
