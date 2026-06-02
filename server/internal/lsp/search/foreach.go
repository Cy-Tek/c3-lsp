package search

import (
	"github.com/pherrymason/c3-lsp/internal/lsp/project_state"
	"github.com/pherrymason/c3-lsp/internal/lsp/search_params"
	"github.com/pherrymason/c3-lsp/pkg/document"
	"github.com/pherrymason/c3-lsp/pkg/option"
	"github.com/pherrymason/c3-lsp/pkg/symbols"
)

// resolveForeachVariableType returns variable with its placeholder foreach item
// type refined from the collection expression that introduced it.
//
// The parser records foreach binders before the full workspace is available, so
// variables like `pixel` in `foreach (&pixel : self.entries)` initially carry
// only their binder metadata. Search has access to ProjectState and can resolve
// `self.entries` through typedefs, imported generic containers, and access-path
// search, then derive the item type from that collection.
func (s Search) resolveForeachVariableType(variable *symbols.Variable, doc *document.Document, state *project_state.ProjectState, debugger FindDebugger) *symbols.Variable {
	if doc == nil {
		return variable
	}

	foreachInfo := variable.GetForeachInfo()
	if foreachInfo.IsNone() {
		return variable
	}

	collectionType := s.resolveForeachCollectionType(foreachInfo.Get(), doc, state, debugger)
	if collectionType.IsNone() {
		return variable
	}

	itemType := collectionType.Get().CollectionElementType()
	if foreachInfo.Get().ByReference && !itemType.IsPointer() {
		itemType = itemType.WithAdditionalPointers(1)
	}

	resolvedVariable := *variable
	resolvedVariable.Type = itemType
	return &resolvedVariable
}

// refineFoundSymbol returns a request-local view of symbol with any delayed
// semantic type information applied.
//
// Parser symbols intentionally stay conservative because some types require
// workspace-level lookup. LSP handlers should pass found symbols through this
// helper before presenting hover, completion details, definition metadata, or
// using the symbol as the base of an access path.
func (s Search) refineFoundSymbol(symbol symbols.Indexable, doc *document.Document, state *project_state.ProjectState, debugger FindDebugger) symbols.Indexable {
	variable, ok := symbol.(*symbols.Variable)
	if !ok {
		return symbol
	}

	return s.resolveForeachVariableType(variable, doc, state, debugger)
}

// resolveForeachCollectionType resolves the expression after `:` in a foreach
// condition to the type of the collection being iterated.
func (s Search) resolveForeachCollectionType(info symbols.ForeachInfo, doc *document.Document, state *project_state.ProjectState, debugger FindDebugger) option.Option[symbols.Type] {
	position := info.CollectionRange.End
	if position.Character > 0 {
		position = position.RewindCharacter()
	}

	searchParams := search_params.BuildSearchBySymbolUnderCursor(
		doc,
		*state.GetUnitModulesByDoc(doc.URI),
		position,
	)
	result := s.findClosestSymbolDeclaration(searchParams, state, debugger.goIn())
	if result.IsNone() {
		return option.None[symbols.Type]()
	}

	return typeOfIndexable(result.Get())
}

// typeOfIndexable returns the semantic type carried by symbols that can appear
// as foreach collection expressions.
func typeOfIndexable(indexable symbols.Indexable) option.Option[symbols.Type] {
	switch typed := indexable.(type) {
	case *symbols.Variable:
		return option.Some(*typed.GetType())
	case *symbols.StructMember:
		return option.Some(*typed.GetType())
	case *symbols.Function:
		return option.Some(*typed.GetReturnType())
	case *symbols.Def:
		if typed.ResolvesToType() {
			return option.Some(*typed.ResolvedType())
		}
	}

	return option.None[symbols.Type]()
}
