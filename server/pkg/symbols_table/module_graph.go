package symbols_table

import (
	"fmt"
	"sort"

	"github.com/pherrymason/c3-lsp/pkg/symbols"
)

// ModuleGraph stores C3 modules by logical module name rather than by source
// document.
//
// Documents still own parser fragments for invalidation, but semantic readers
// use graph nodes so a multi-file module behaves as one module surface for type
// resolution, completion, hover, and indexes.
type ModuleGraph struct {
	nodes          map[string]*ModuleNode
	docToFragments map[string]map[string]*symbols.Module
}

// NewModuleGraph creates an empty logical module graph.
func NewModuleGraph() *ModuleGraph {
	return &ModuleGraph{
		nodes:          make(map[string]*ModuleNode),
		docToFragments: make(map[string]map[string]*symbols.Module),
	}
}

// ReplaceDocument replaces every module fragment previously contributed by
// docId with the modules from unitModules.
func (g *ModuleGraph) ReplaceDocument(docId string, unitModules UnitModules) {
	g.DeleteDocument(docId)

	fragments := make(map[string]*symbols.Module)
	for _, module := range unitModules.Modules() {
		moduleName := module.GetName()
		fragmentID := module.GetModuleDeclarationID()
		if fragmentID == "" {
			fragmentID = fmt.Sprintf("%s:%s", docId, moduleName)
		}
		node := g.nodes[moduleName]
		if node == nil {
			node = newModuleNode(moduleName)
			g.nodes[moduleName] = node
		}
		node.fragmentsByID[fragmentID] = module
		node.invalidateSurface()
		fragments[fragmentID] = module
	}

	if len(fragments) > 0 {
		g.docToFragments[docId] = fragments
	}
}

// DeleteDocument removes every fragment contributed by docId.
func (g *ModuleGraph) DeleteDocument(docId string) {
	for _, module := range g.docToFragments[docId] {
		moduleName := module.GetName()
		node := g.nodes[moduleName]
		if node == nil {
			continue
		}
		delete(node.fragmentsByID, module.GetModuleDeclarationID())
		node.invalidateSurface()
		if len(node.fragmentsByID) == 0 {
			delete(g.nodes, moduleName)
		}
	}
	delete(g.docToFragments, docId)
}

// RenameDocument retags fragments contributed by oldDocId to newDocId.
func (g *ModuleGraph) RenameDocument(oldDocId string, newDocId string) {
	fragments := g.docToFragments[oldDocId]
	if len(fragments) == 0 {
		return
	}

	delete(g.docToFragments, oldDocId)
	g.docToFragments[newDocId] = fragments

	for oldFragmentID, module := range fragments {
		moduleName := module.GetName()
		retagModuleDocumentURI(module, newDocId)
		node := g.nodes[moduleName]
		if node == nil {
			continue
		}
		delete(node.fragmentsByID, oldFragmentID)
		node.fragmentsByID[module.GetModuleDeclarationID()] = module
		node.invalidateSurface()
	}
}

// Get returns the graph node for moduleName, if one exists.
func (g *ModuleGraph) Get(moduleName string) *ModuleNode {
	return g.nodes[moduleName]
}

// FragmentsForDocument returns the parser module fragments contributed by docId.
//
// The returned modules are the raw per-document fragments (their child symbols
// are the same pointers exposed through the merged surfaces), which lets callers
// re-index a single document's declarations without rebuilding every module.
func (g *ModuleGraph) FragmentsForDocument(docId string) []*symbols.Module {
	fragments := g.docToFragments[docId]
	if len(fragments) == 0 {
		return nil
	}

	modules := make([]*symbols.Module, 0, len(fragments))
	for _, module := range fragments {
		modules = append(modules, module)
	}
	return modules
}

// Modules returns one canonical surface per logical module in deterministic
// module-name order.
func (g *ModuleGraph) Modules() []*symbols.Module {
	return g.ModulesForDocument("")
}

// ModulesForDocument returns one canonical surface per logical module while
// preferring declarations from preferredDoc when duplicate symbols collapse.
func (g *ModuleGraph) ModulesForDocument(preferredDoc string) []*symbols.Module {
	moduleNames := make([]string, 0, len(g.nodes))
	for moduleName := range g.nodes {
		moduleNames = append(moduleNames, moduleName)
	}
	sort.Strings(moduleNames)

	modules := make([]*symbols.Module, 0, len(moduleNames))
	for _, moduleName := range moduleNames {
		modules = append(modules, g.nodes[moduleName].SurfaceForDocument(preferredDoc))
	}

	return modules
}

// Clone returns an independent graph map that points at the same immutable
// parser fragments. Speculative completion can replace one document in the
// clone without mutating the real graph.
func (g *ModuleGraph) Clone() *ModuleGraph {
	clone := NewModuleGraph()
	for docId, fragments := range g.docToFragments {
		clonedFragments := make(map[string]*symbols.Module, len(fragments))
		for fragmentID, module := range fragments {
			clonedFragments[fragmentID] = module
			moduleName := module.GetName()
			node := clone.nodes[moduleName]
			if node == nil {
				node = newModuleNode(moduleName)
				// The clone shares fragment pointers, so the source node's memoized
				// surface is valid for the clone too. Carrying it over keeps
				// speculative completion states (which clone the whole graph on every
				// bare-dot request) from rebuilding every unchanged module surface.
				node.cachedSurface = g.nodes[moduleName].cachedSurface
				clone.nodes[moduleName] = node
			}
			node.fragmentsByID[fragmentID] = module
		}
		clone.docToFragments[docId] = clonedFragments
	}

	return clone
}

// ModuleNode represents one logical C3 module assembled from one or more source
// document fragments.
type ModuleNode struct {
	name          string
	fragmentsByID map[string]*symbols.Module
	// cachedSurface memoizes the deterministic (preferredDoc == "") merged
	// surface. Rebuilding every module surface on each keystroke is the dominant
	// per-change cost, and a module's surface only changes when one of its own
	// fragments changes, so the cache is invalidated exactly then.
	cachedSurface *symbols.Module
}

// invalidateSurface drops the memoized surface after this node's fragments
// change so the next reader rebuilds from the current fragments.
func (n *ModuleNode) invalidateSurface() {
	n.cachedSurface = nil
}

// newModuleNode creates the in-memory graph node for one logical module name.
//
// Fragments are keyed by module declaration ID so document refresh, delete, and
// rename can update repeated same-name declarations independently while keeping
// the logical module identity stable.
func newModuleNode(name string) *ModuleNode {
	return &ModuleNode{
		name:          name,
		fragmentsByID: make(map[string]*symbols.Module),
	}
}

// Surface returns a canonical module view using deterministic document order.
func (n *ModuleNode) Surface() *symbols.Module {
	return n.SurfaceForDocument("")
}

// SurfaceForDocument returns a canonical module view that prefers preferredDoc
// when duplicate declarations collapse. This keeps current-file declarations
// dominant for editor-facing features while preserving deterministic fallback
// order for global indexes.
func (n *ModuleNode) SurfaceForDocument(preferredDoc string) *symbols.Module {
	// The default surface is read-only for index/type-resolution callers and is
	// rebuilt only when this node's fragments change, so it is safe to memoize.
	// A preferred-document request only reorders fragments when that document
	// actually contributes one to this module; otherwise the fragment order — and
	// therefore the surface — is identical to the default, so the cache is reused.
	// This keeps completion's per-module scope scan (which passes the current
	// document as preferredDoc) off the rebuild path for every unrelated module.
	useCache := preferredDoc == "" || !n.hasFragmentFromDocument(preferredDoc)
	if useCache && n.cachedSurface != nil {
		return n.cachedSurface
	}

	fragmentIDs := n.orderedFragmentIds(preferredDoc)
	if len(fragmentIDs) == 0 {
		empty := symbols.NewModule(n.name, "", symbols.Range{}, symbols.Range{})
		if useCache {
			n.cachedSurface = empty
		}
		return empty
	}

	first := n.fragmentsByID[fragmentIDs[0]]
	surface := symbols.NewModule(
		n.name,
		first.GetDocumentURI(),
		first.GetIdRange(),
		first.GetDocumentRange(),
	)
	surface.SetModuleDeclarationID(first.GetModuleDeclarationID())
	surface.GenericParameters = make(map[string]*symbols.GenericParameter)
	surface.SetAttributes(first.GetAttributes())
	if first.GetDocComment() != nil {
		surface.SetDocComment(first.GetDocComment())
	}

	seenImports := make(map[string]bool)
	seenImportDeclarations := make(map[string]bool)
	seenFaults := make(map[string]bool)
	seenFunctions := make(map[string]bool)

	for _, fragmentID := range fragmentIDs {
		fragment := n.fragmentsByID[fragmentID]
		for _, imported := range fragment.ImportDeclarations {
			if imported.Path == n.name {
				continue
			}
			if !seenImports[imported.Path] {
				seenImports[imported.Path] = true
				surface.Imports = append(surface.Imports, imported.Path)
			}
			importKey := fmt.Sprintf("%s:%v", imported.Path, imported.Attributes)
			if seenImportDeclarations[importKey] {
				continue
			}
			seenImportDeclarations[importKey] = true
			surface.ImportDeclarations = append(surface.ImportDeclarations, imported)
		}

		for _, variable := range fragment.Variables {
			if _, exists := surface.Variables[variable.GetName()]; !exists {
				surface.AddVariable(variable)
			}
		}
		for _, enum := range fragment.Enums {
			if _, exists := surface.Enums[enum.GetName()]; !exists {
				surface.AddEnum(enum)
			}
		}
		for _, constDef := range fragment.ConstDefs {
			if _, exists := surface.ConstDefs[constDef.GetName()]; !exists {
				surface.AddConstDef(constDef)
			}
		}
		for _, fault := range fragment.Faults {
			docRange := fault.GetDocumentRange()
			key := fmt.Sprintf(
				"%s:%s:%d:%d:%d:%d",
				fault.GetDocumentURI(),
				fault.GetFQN(),
				docRange.Start.Line,
				docRange.Start.Character,
				docRange.End.Line,
				docRange.End.Character,
			)
			if !seenFaults[key] {
				seenFaults[key] = true
				surface.AddFault(fault)
			}
		}
		for _, strukt := range fragment.Structs {
			if _, exists := surface.Structs[strukt.GetName()]; !exists {
				surface.AddStruct(strukt)
			}
		}
		for _, bitstruct := range fragment.Bitstructs {
			if _, exists := surface.Bitstructs[bitstruct.GetName()]; !exists {
				surface.AddBitstruct(bitstruct)
			}
		}
		for _, def := range fragment.Defs {
			if _, exists := surface.Defs[def.GetName()]; !exists {
				surface.AddDef(def)
			}
		}
		for _, distinct := range fragment.Distincts {
			if _, exists := surface.Distincts[distinct.GetName()]; !exists {
				surface.AddDistinct(distinct)
			}
		}
		for _, interf := range fragment.Interfaces {
			if _, exists := surface.Interfaces[interf.GetName()]; !exists {
				surface.AddInterface(interf)
			}
		}
		for _, function := range fragment.ChildrenFunctions {
			key := fmt.Sprintf("%d:%s:%s", function.GetKind(), function.GetName(), function.DisplaySignature(false))
			if !seenFunctions[key] {
				seenFunctions[key] = true
				surface.AddFunction(function)
			}
		}
		for name, generic := range fragment.GenericParameters {
			if _, exists := surface.GenericParameters[name]; !exists {
				surface.GenericParameters[name] = generic
				surface.Insert(generic)
			}
		}
	}

	if useCache {
		n.cachedSurface = surface
	}

	return surface
}

// hasFragmentFromDocument reports whether docId contributes a fragment to this
// module node. It is used to decide whether a preferred-document surface differs
// from the memoized default surface.
func (n *ModuleNode) hasFragmentFromDocument(docId string) bool {
	for _, module := range n.fragmentsByID {
		if module.GetDocumentURI() == docId {
			return true
		}
	}
	return false
}

// orderedFragmentIds returns the deterministic fragment order used for surface
// construction.
//
// preferredDoc, when present, is moved to the front so callers such as
// completion can keep current-file duplicate declarations dominant. All
// remaining fragments are sorted by declaration ID to keep indexes and tests
// stable across Go map iteration order.
func (n *ModuleNode) orderedFragmentIds(preferredDoc string) []string {
	preferredFragmentIds := []string{}
	otherFragmentIds := []string{}
	for fragmentID, module := range n.fragmentsByID {
		if module.GetDocumentURI() == preferredDoc {
			preferredFragmentIds = append(preferredFragmentIds, fragmentID)
		} else {
			otherFragmentIds = append(otherFragmentIds, fragmentID)
		}
	}
	sort.Strings(preferredFragmentIds)
	sort.Strings(otherFragmentIds)

	return append(preferredFragmentIds, otherFragmentIds...)
}

// retagModuleDocumentURI updates the document ownership embedded in a module
// fragment and its direct children.
//
// RenameDocument uses this so canonical surfaces and rebuilt indexes report the
// new document URI and declaration ID after a file rename. The graph still
// stores the same parsed symbol pointers; only their ownership tags change.
func retagModuleDocumentURI(module *symbols.Module, docId string) {
	module.SetDocumentURI(docId)
	module.SetModuleDeclarationID(symbols.NewModuleDeclarationID(docId, module.GetName(), module.GetDocumentRange().Start))
	for _, variable := range module.Variables {
		variable.SetDocumentURI(docId)
	}
	for _, enum := range module.Enums {
		enum.SetDocumentURI(docId)
		for _, enumerator := range enum.GetEnumerators() {
			enumerator.SetDocumentURI(docId)
		}
		for _, assoc := range enum.GetAssociatedValues() {
			assoc.SetDocumentURI(docId)
		}
	}
	for _, constDef := range module.ConstDefs {
		constDef.SetDocumentURI(docId)
		for _, constant := range constDef.GetConstants() {
			constant.SetDocumentURI(docId)
		}
	}
	for _, fault := range module.Faults {
		fault.SetDocumentURI(docId)
		for _, constant := range fault.GetConstants() {
			constant.SetDocumentURI(docId)
		}
	}
	for _, strukt := range module.Structs {
		strukt.SetDocumentURI(docId)
		for _, member := range strukt.GetMembers() {
			member.SetDocumentURI(docId)
		}
	}
	for _, bitstruct := range module.Bitstructs {
		bitstruct.SetDocumentURI(docId)
		for _, member := range bitstruct.Members() {
			member.SetDocumentURI(docId)
		}
	}
	for _, def := range module.Defs {
		def.SetDocumentURI(docId)
	}
	for _, distinct := range module.Distincts {
		distinct.SetDocumentURI(docId)
	}
	for _, interf := range module.Interfaces {
		interf.SetDocumentURI(docId)
	}
	for _, function := range module.ChildrenFunctions {
		function.SetDocumentURI(docId)
		for _, variable := range function.Variables {
			variable.SetDocumentURI(docId)
		}
	}
	for _, generic := range module.GenericParameters {
		generic.SetDocumentURI(docId)
	}
}
