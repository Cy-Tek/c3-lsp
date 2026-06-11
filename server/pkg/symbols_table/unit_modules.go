package symbols_table

import (
	"github.com/pherrymason/c3-lsp/pkg/data"
	idx "github.com/pherrymason/c3-lsp/pkg/symbols"
	sitter "github.com/smacker/go-tree-sitter"
)

type UnitModules struct {
	docId   *string
	modules data.OrderedMap[*idx.Module]
}

func NewParsedModules(docId *string) UnitModules {
	return UnitModules{
		docId:   docId,
		modules: *data.NewOrderedMap[*idx.Module](),
	}
}

func (ps UnitModules) DocId() string {
	return *ps.docId
}

func (ps *UnitModules) ModuleIds() []string {
	moduleIds := []string{}
	for _, module := range ps.modules.Values() {
		moduleIds = append(moduleIds, module.GetName())
	}
	return moduleIds
}

func moduleStorageKey(module *idx.Module) string {
	if module.GetModuleDeclarationID() != "" {
		return module.GetModuleDeclarationID()
	}

	return module.GetName()
}

func (ps *UnitModules) GetOrInitModule(moduleName string, docId *string, rootNode *sitter.Node, anonymousModuleName bool) *idx.Module {
	if anonymousModuleName {
		// Build module name from filename
		moduleName = idx.NormalizeModuleName(*docId)
	}

	module, exists := ps.modules.Get(moduleName)
	if !exists {
		module = idx.NewModule(
			moduleName,
			*docId,
			idx.NewRangeFromTreeSitterPositions(
				rootNode.StartPoint(),
				rootNode.EndPoint(),
			),
			idx.NewRangeFromTreeSitterPositions(
				rootNode.StartPoint(),
				rootNode.EndPoint(),
			),
		)
		module.SetModuleDeclarationID(idx.NewModuleDeclarationID(*docId, moduleName, module.GetDocumentRange().Start))

		ps.modules.Set(moduleName, module)
	}

	return module
}

func (ps *UnitModules) UpdateOrInitModule(module *idx.Module, rootNode *sitter.Node) *idx.Module {
	storageKey := moduleStorageKey(module)

	existingModule, exists := ps.modules.Get(storageKey)
	if !exists {
		ps.modules.Set(storageKey, module)
	} else {
		// Update stored module
		existingModule.SetAttributes(module.GetAttributes())
		existingModule.SetGenericParameters(module.GenericParameters)
		return existingModule
	}

	return module
}

func (ps *UnitModules) RegisterModule(symbol *idx.Module) {
	ps.modules.Set(moduleStorageKey(symbol), symbol)
}

// MergeModule folds symbol declarations from module into an existing module
// with the same name, or registers module when it is the first declaration.
//
// C3 stdlib and dependency modules often span several files. A plain map set
// would let later files replace earlier declarations; merging preserves the
// complete module surface for completion and definition lookup.
func (ps *UnitModules) MergeModule(module *idx.Module) *idx.Module {
	existingModule := ps.Get(module.GetName())
	if existingModule == nil {
		ps.RegisterModule(module)
		return module
	}

	existingModule.AddImportDeclarations(module.ImportDeclarations)
	for _, variable := range module.Variables {
		existingModule.AddVariable(variable)
	}
	for _, enum := range module.Enums {
		existingModule.AddEnum(enum)
	}
	for _, constDef := range module.ConstDefs {
		existingModule.AddConstDef(constDef)
	}
	for _, fault := range module.Faults {
		existingModule.AddFault(fault)
	}
	for _, strukt := range module.Structs {
		existingModule.AddStruct(strukt)
	}
	for _, bitstruct := range module.Bitstructs {
		existingModule.AddBitstruct(bitstruct)
	}
	for _, def := range module.Defs {
		existingModule.AddDef(def)
	}
	for _, distinct := range module.Distincts {
		existingModule.AddDistinct(distinct)
	}
	for _, interf := range module.Interfaces {
		existingModule.AddInterface(interf)
	}
	for _, function := range module.ChildrenFunctions {
		existingModule.AddFunction(function)
	}
	for name, generic := range module.GenericParameters {
		existingModule.GenericParameters[name] = generic
	}

	return existingModule
}

func (ps *UnitModules) Get(moduleName string) *idx.Module {
	mod, ok := ps.modules.Get(moduleName)
	if ok {
		return mod
	}

	for _, module := range ps.modules.Values() {
		if module.GetName() == moduleName {
			return module
		}
	}

	return nil
}

func (ps UnitModules) GetLoadableModules(modulePath idx.ModulePath) []*idx.Module {
	var mods []*idx.Module
	for _, scope := range ps.Modules() {
		if scope.GetModule().IsImplicitlyImported(modulePath) {
			mods = append(mods, scope)
		}
	}

	return mods
}

func (ps UnitModules) HasImplicitLoadableModules(modulePath idx.ModulePath) bool {
	for _, scope := range ps.Modules() {
		if scope.GetModule().IsImplicitlyImported(modulePath) {
			return true
		}
	}

	return false
}

func (ps UnitModules) HasExplicitlyImportedModules(modulePath idx.ModulePath) bool {
	for _, scope := range ps.Modules() {
		if modulePath.IsSubModuleOf(scope.GetModule()) {
			return true
		}

		/*
			if scope.GetModule().IsImplicitlyImported(modulePath) {
				return true
			}
		*/
	}

	return false
}

// Returns modules sorted by value
func (ps UnitModules) Modules() []*idx.Module {
	return ps.modules.Values()
}

func (ps UnitModules) FindContextModuleInCursorPosition(position idx.Position) string {
	closerPreviousRange := idx.NewRange(0, 0, 0, 0)
	priorModule := ""
	for _, module := range ps.modules.Values() {

		if module.GetDocumentRange().HasPosition(position) {
			return module.GetModule().GetName()
		}

		if module.GetDocumentRange().IsBeforePosition(position) {
			if closerPreviousRange.IsAfter(module.GetDocumentRange()) {
				closerPreviousRange = module.GetDocumentRange()
				priorModule = module.GetName()
			}
		}
	}

	if priorModule != "" {
		mod, _ := ps.modules.Get(priorModule)
		return mod.GetModule().GetName()
	}

	return ""
}
