package symbols_table

import (
	"github.com/pherrymason/c3-lsp/pkg/option"
	"github.com/pherrymason/c3-lsp/pkg/symbols"
	protocol "github.com/tliron/glsp/protocol_3_16"
)

type SymbolsTable struct {
	// parsedModulesByDocument stores the latest parsed modules for every open or
	// indexed document. Register replaces a document's entry on refresh so callers
	// can treat the table as the current semantic snapshot.
	parsedModulesByDocument map[protocol.DocumentUri]UnitModules

	// pendingByDocument stores unresolved-type work owned by the latest parse of
	// each document. Keeping pending work document-scoped prevents repeated
	// didChange refreshes from appending duplicate stale work into the global
	// resolver queue.
	pendingByDocument map[protocol.DocumentUri]PendingToResolve

	// pendingToResolve is a rebuilt aggregate view over pendingByDocument used by
	// the resolver and tests. It is recreated on every Register/Delete/Rename so
	// solved and unsolved entries reflect the current document generation rather
	// than all historical edits.
	pendingToResolve PendingToResolve
}

func NewSymbolsTable() SymbolsTable {
	return SymbolsTable{
		parsedModulesByDocument: make(map[protocol.DocumentUri]UnitModules),
		pendingByDocument:       make(map[protocol.DocumentUri]PendingToResolve),
		pendingToResolve:        NewPendingToResolve(),
	}
}

func (st *SymbolsTable) Register(unitModules UnitModules, pendingToResolve PendingToResolve) {
	docId := protocol.DocumentUri(unitModules.DocId())
	st.parsedModulesByDocument[docId] = unitModules
	st.pendingByDocument[docId] = pendingToResolve
	st.rebuildPendingToResolve()
	st.resolveTypes()
}

func (st *SymbolsTable) DeleteDocument(docId string) {
	documentUri := protocol.DocumentUri(docId)
	delete(st.parsedModulesByDocument, documentUri)
	delete(st.pendingByDocument, documentUri)
	st.rebuildPendingToResolve()
}
func (st *SymbolsTable) RenameDocument(oldDocId string, newDocId string) {
	oldDocumentUri := protocol.DocumentUri(oldDocId)
	newDocumentUri := protocol.DocumentUri(newDocId)
	if val, ok := st.parsedModulesByDocument[oldDocumentUri]; ok {
		// Asignar el valor a la nueva clave
		st.parsedModulesByDocument[newDocumentUri] = val
		// Eliminar la clave antigua
		delete(st.parsedModulesByDocument, oldDocumentUri)
	}
	if val, ok := st.pendingByDocument[oldDocumentUri]; ok {
		st.pendingByDocument[newDocumentUri] = val
		delete(st.pendingByDocument, oldDocumentUri)
		st.rebuildPendingToResolve()
	}
}

func (st *SymbolsTable) GetByDoc(docId string) *UnitModules {
	value, _ := st.parsedModulesByDocument[docId]
	return &value
}

func (st SymbolsTable) All() map[protocol.DocumentUri]UnitModules {
	return st.parsedModulesByDocument
}

// CloneForSpeculation returns a shallow copy of the parsed module map with a
// fresh pending-resolution queue. Completion-time speculative parses register
// temporary symbols into this clone so unresolved-type bookkeeping from the
// placeholder source cannot leak into the real project symbols table.
func (st SymbolsTable) CloneForSpeculation() SymbolsTable {
	parsedModulesByDocument := make(map[protocol.DocumentUri]UnitModules, len(st.parsedModulesByDocument))
	for docId, unitModules := range st.parsedModulesByDocument {
		parsedModulesByDocument[docId] = unitModules
	}

	return SymbolsTable{
		parsedModulesByDocument: parsedModulesByDocument,
		pendingByDocument:       make(map[protocol.DocumentUri]PendingToResolve),
		pendingToResolve:        NewPendingToResolve(),
	}
}

// rebuildPendingToResolve recreates the global resolver queue from the latest
// pending work owned by each document. This keeps Register idempotent for a
// document refresh: the refreshed document replaces its prior pending entries
// instead of appending duplicates from previous text generations.
func (st *SymbolsTable) rebuildPendingToResolve() {
	pendingToResolve := NewPendingToResolve()
	for _, documentPending := range st.pendingByDocument {
		pendingToResolve.Merge(documentPending)
	}
	st.pendingToResolve = pendingToResolve
}

// Processes pending Types to resolve, searching
func (st *SymbolsTable) resolveTypes() {

	// Review all pending types, and see if we can resolve them
	for moduleName, typesContext := range st.pendingToResolve.typesByModule {
		// Reviewing types in `moduleName`
		for x := len(typesContext) - 1; x >= 0; x-- {
			if typesContext[x].IsSolved() {
				continue
			}

			st.tryToSolveType(&typesContext[x], moduleName)
		}
	}

	// Resolve inline sub struct
	st.expendStructSubtypes()
}

func (st *SymbolsTable) tryToSolveType(typeContext *PendingTypeContext, moduleName string) {
	if len(typeContext.contextModule.Imports) > 0 {
		// Check inside imported modules
		for _, imported := range typeContext.contextModule.Imports {
			mpath := symbols.NewModulePathFromString(imported)

			// Loop through project modules searching for `imported`
			for _, parsedModules := range st.parsedModulesByDocument {

				if !parsedModules.HasExplicitlyImportedModules(mpath) {
					continue
				}

				moduleOption := st.findTypeInModules(typeContext.vType)
				if moduleOption.IsSome() {
					// Found in same file! Fix it
					typeContext.vType.SetModule(moduleOption.Get())
					typeContext.Solve()
				}

			}
		}
		// Not found! Keep it registered as pending
	} else {
		moduleOption := st.findTypeInModules(typeContext.vType)
		if moduleOption.IsSome() {
			// Found in same file! Fix it
			typeContext.vType.SetModule(moduleOption.Get())
			typeContext.Solve()
		}
	}
}

func (st *SymbolsTable) findTypeInModules(vType *symbols.Type) option.Option[string] {
	vTypeName := vType.GetName()
	for _, parsedModules := range st.parsedModulesByDocument {
		// Use ModuleIds() to cheaply copy the slice of module names
		// Using Modules() appears to lead to expensive clones
		for _, moduleName := range parsedModules.ModuleIds() {
			module := parsedModules.Get(moduleName)

			// Use ChildrenNames() since we are only comparing names
			// Avoid expensive cloning of children
			for _, childName := range module.ChildrenNames() {
				if childName == vTypeName {
					// Found!
					return option.Some(module.GetName())
				}
			}
		}
	}

	return option.None[string]()
}

// Resolves inline sub structs
func (st *SymbolsTable) expendStructSubtypes() {

	if len(st.pendingToResolve.subtyptingToResolve) == 0 {
		return
	}

	for _, struktWithSubtyping := range st.pendingToResolve.subtyptingToResolve {
		for _, inlinedMemberName := range struktWithSubtyping.members {

			// Go through all parsed modules searching structs with members to inline
			for _, parsedModules := range st.parsedModulesByDocument {
				for _, module := range parsedModules.Modules() {
					// Search
					for _, strukt := range module.Structs {
						if strukt.GetName() == inlinedMemberName.GetName() {
							struktWithSubtyping.strukt.InheritMembersFrom(inlinedMemberName.GetName(), strukt)
						}
					}
				}
			}
		}
	}

	st.pendingToResolve.subtyptingToResolve = []StructWithSubtyping{}
}
