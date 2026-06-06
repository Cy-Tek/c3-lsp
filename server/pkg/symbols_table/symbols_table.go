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

	// moduleGraph stores the canonical logical module graph assembled from the
	// latest per-document fragments. The document table remains the invalidation
	// source, while semantic readers can use the graph to avoid duplicated module
	// fragments.
	moduleGraph *ModuleGraph
}

// typeResolutionLookup is a per-resolver-pass read model over the canonical
// module graph.
//
// Module surfaces are synthetic and moderately expensive to build because they
// merge every fragment in a logical module. Pending type resolution may check
// many unresolved types in one pass, so this cache keeps the graph as the
// semantic source of truth without rebuilding every surface for every lookup.
type typeResolutionLookup struct {
	modules []*symbols.Module
	types   map[string]string
}

func NewSymbolsTable() SymbolsTable {
	return SymbolsTable{
		parsedModulesByDocument: make(map[protocol.DocumentUri]UnitModules),
		pendingByDocument:       make(map[protocol.DocumentUri]PendingToResolve),
		pendingToResolve:        NewPendingToResolve(),
		moduleGraph:             NewModuleGraph(),
	}
}

func (st *SymbolsTable) Register(unitModules UnitModules, pendingToResolve PendingToResolve) {
	docId := protocol.DocumentUri(unitModules.DocId())
	st.parsedModulesByDocument[docId] = unitModules
	st.pendingByDocument[docId] = pendingToResolve
	st.moduleGraph.ReplaceDocument(string(docId), unitModules)
	st.rebuildPendingToResolve()
	st.resolveTypes()
}

func (st *SymbolsTable) DeleteDocument(docId string) {
	documentUri := protocol.DocumentUri(docId)
	delete(st.parsedModulesByDocument, documentUri)
	delete(st.pendingByDocument, documentUri)
	st.moduleGraph.DeleteDocument(docId)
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
	st.moduleGraph.RenameDocument(oldDocId, newDocId)
}

func (st *SymbolsTable) GetByDoc(docId string) *UnitModules {
	value, _ := st.parsedModulesByDocument[docId]
	return &value
}

func (st SymbolsTable) All() map[protocol.DocumentUri]UnitModules {
	return st.parsedModulesByDocument
}

// ModuleGraph returns the canonical logical module graph.
func (st SymbolsTable) ModuleGraph() *ModuleGraph {
	return st.moduleGraph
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
		moduleGraph:             st.moduleGraph.Clone(),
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
	lookup := newTypeResolutionLookup(st.moduleGraph.Modules())

	// Review all pending types, and see if we can resolve them
	for moduleName, typesContext := range st.pendingToResolve.typesByModule {
		// Reviewing types in `moduleName`
		for x := len(typesContext) - 1; x >= 0; x-- {
			if typesContext[x].IsSolved() {
				continue
			}

			st.tryToSolveType(&typesContext[x], moduleName, lookup)
		}
	}

	// Resolve inline sub struct
	st.expendStructSubtypes(lookup.modules)
}

func (st *SymbolsTable) tryToSolveType(typeContext *PendingTypeContext, moduleName string, lookup typeResolutionLookup) {
	if len(typeContext.contextModule.Imports) > 0 {
		// Check inside imported modules
		for _, imported := range typeContext.contextModule.Imports {
			mpath := symbols.NewModulePathFromString(imported)

			if lookup.hasExplicitlyImportedModule(mpath) {
				moduleOption := lookup.findType(typeContext.vType)
				if moduleOption.IsSome() {
					// Found in same file! Fix it
					typeContext.vType.SetModule(moduleOption.Get())
					typeContext.Solve()
				}
			}
		}
		// Not found! Keep it registered as pending
	} else {
		moduleOption := lookup.findType(typeContext.vType)
		if moduleOption.IsSome() {
			// Found in same file! Fix it
			typeContext.vType.SetModule(moduleOption.Get())
			typeContext.Solve()
		}
	}
}

// newTypeResolutionLookup creates an indexed view of canonical modules for one
// pending-resolution pass.
//
// The first module encountered for a child name wins, matching the previous
// deterministic module-order scan while avoiding repeated surface construction
// and repeated child-name scans.
func newTypeResolutionLookup(modules []*symbols.Module) typeResolutionLookup {
	lookup := typeResolutionLookup{
		modules: modules,
		types:   make(map[string]string),
	}

	for _, module := range modules {
		for _, childName := range module.ChildrenNames() {
			if _, exists := lookup.types[childName]; !exists {
				lookup.types[childName] = module.GetName()
			}
		}
	}

	return lookup
}

func (lookup typeResolutionLookup) findType(vType *symbols.Type) option.Option[string] {
	vTypeName := vType.GetName()
	moduleName, found := lookup.types[vTypeName]
	if !found {
		return option.None[string]()
	}

	return option.Some(moduleName)
}

// hasExplicitlyImportedModule reports whether the canonical graph contains a
// module that satisfies an explicit import path.
//
// Pending type resolution uses this before resolving an imported type name so
// the import check is based on logical modules rather than per-document module
// fragments.
func (lookup typeResolutionLookup) hasExplicitlyImportedModule(modulePath symbols.ModulePath) bool {
	for _, module := range lookup.modules {
		if modulePath.IsSubModuleOf(module.GetModule()) {
			return true
		}
	}

	return false
}

// Resolves inline sub structs
func (st *SymbolsTable) expendStructSubtypes(modules []*symbols.Module) {

	if len(st.pendingToResolve.subtyptingToResolve) == 0 {
		return
	}

	for _, struktWithSubtyping := range st.pendingToResolve.subtyptingToResolve {
		for _, inlinedMemberName := range struktWithSubtyping.members {

			// Go through all canonical modules searching structs with members to inline
			for _, module := range modules {
				for _, strukt := range module.Structs {
					if strukt.GetName() == inlinedMemberName.GetName() {
						struktWithSubtyping.strukt.InheritMembersFrom(inlinedMemberName.GetName(), strukt)
					}
				}
			}
		}
	}

	st.pendingToResolve.subtyptingToResolve = []StructWithSubtyping{}
}
