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
		node := g.nodes[moduleName]
		if node == nil {
			node = newModuleNode(moduleName)
			g.nodes[moduleName] = node
		}
		node.fragmentsByDocument[docId] = module
		fragments[moduleName] = module
	}

	if len(fragments) > 0 {
		g.docToFragments[docId] = fragments
	}
}

// DeleteDocument removes every fragment contributed by docId.
func (g *ModuleGraph) DeleteDocument(docId string) {
	for moduleName := range g.docToFragments[docId] {
		node := g.nodes[moduleName]
		if node == nil {
			continue
		}
		delete(node.fragmentsByDocument, docId)
		if len(node.fragmentsByDocument) == 0 {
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

	for moduleName, module := range fragments {
		retagModuleDocumentURI(module, newDocId)
		node := g.nodes[moduleName]
		if node == nil {
			continue
		}
		delete(node.fragmentsByDocument, oldDocId)
		node.fragmentsByDocument[newDocId] = module
	}
}

// Get returns the graph node for moduleName, if one exists.
func (g *ModuleGraph) Get(moduleName string) *ModuleNode {
	return g.nodes[moduleName]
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
		for moduleName, module := range fragments {
			clonedFragments[moduleName] = module
			node := clone.nodes[moduleName]
			if node == nil {
				node = newModuleNode(moduleName)
				clone.nodes[moduleName] = node
			}
			node.fragmentsByDocument[docId] = module
		}
		clone.docToFragments[docId] = clonedFragments
	}

	return clone
}

// ModuleNode represents one logical C3 module assembled from one or more source
// document fragments.
type ModuleNode struct {
	name                string
	fragmentsByDocument map[string]*symbols.Module
}

// newModuleNode creates the in-memory graph node for one logical module name.
//
// Fragments are keyed by document URI so document refresh, delete, and rename
// can update only the declarations that came from the touched file while keeping
// the logical module identity stable.
func newModuleNode(name string) *ModuleNode {
	return &ModuleNode{
		name:                name,
		fragmentsByDocument: make(map[string]*symbols.Module),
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
	docIds := n.orderedDocumentIds(preferredDoc)
	if len(docIds) == 0 {
		return symbols.NewModule(n.name, "", symbols.Range{}, symbols.Range{})
	}

	first := n.fragmentsByDocument[docIds[0]]
	surface := symbols.NewModule(
		n.name,
		first.GetDocumentURI(),
		first.GetIdRange(),
		first.GetDocumentRange(),
	)
	surface.GenericParameters = make(map[string]*symbols.GenericParameter)
	surface.SetAttributes(first.GetAttributes())
	if first.GetDocComment() != nil {
		surface.SetDocComment(first.GetDocComment())
	}

	seenImports := make(map[string]bool)
	seenFaults := make(map[string]bool)
	seenFunctions := make(map[string]bool)

	for _, docId := range docIds {
		fragment := n.fragmentsByDocument[docId]
		for _, imported := range fragment.Imports {
			if imported == n.name || seenImports[imported] {
				continue
			}
			seenImports[imported] = true
			surface.Imports = append(surface.Imports, imported)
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

	return surface
}

// orderedDocumentIds returns the deterministic fragment order used for surface
// construction.
//
// preferredDoc, when present, is moved to the front so callers such as
// completion can keep current-file duplicate declarations dominant. All
// remaining fragments are sorted by document URI to keep indexes and tests
// stable across Go map iteration order.
func (n *ModuleNode) orderedDocumentIds(preferredDoc string) []string {
	docIds := make([]string, 0, len(n.fragmentsByDocument))
	for docId := range n.fragmentsByDocument {
		if docId != preferredDoc {
			docIds = append(docIds, docId)
		}
	}
	sort.Strings(docIds)
	if preferredDoc != "" {
		if _, exists := n.fragmentsByDocument[preferredDoc]; exists {
			docIds = append([]string{preferredDoc}, docIds...)
		}
	}

	return docIds
}

// retagModuleDocumentURI updates the document ownership embedded in a module
// fragment and its direct children.
//
// RenameDocument uses this so canonical surfaces and rebuilt indexes report the
// new document URI after a file rename. The graph still stores the same parsed
// symbol pointers; only their ownership tag changes.
func retagModuleDocumentURI(module *symbols.Module, docId string) {
	module.SetDocumentURI(docId)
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
