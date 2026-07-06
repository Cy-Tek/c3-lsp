package search

import (
	"fmt"
	"strings"

	p "github.com/pherrymason/c3-lsp/internal/lsp/project_state"
	"github.com/pherrymason/c3-lsp/pkg/option"
	"github.com/pherrymason/c3-lsp/pkg/symbols"
)

type FindSymbolsParams struct {
	docId              string
	scopedToModulePath option.Option[symbols.ModulePath]
	position           option.Option[symbols.Position]

	// includeReceiverMethods allows internal semantic lookups to inspect
	// receiver methods after a caller has already proven it is resolving an
	// instance-member operation. User-facing scope and module completions leave
	// this false so `Type.method` symbols do not appear as free functions.
	includeReceiverMethods bool
}

// scopedCompletionModule describes a module visible from a completion request
// plus the visibility metadata needed by callers that do not need to materialize
// every symbol in that module. The method-completion path uses this to filter
// indexed receiver methods by the same module/private rules as findSymbolsInScope
// without scanning every visible non-method symbol.
type scopedCompletionModule struct {
	// module is a parsed module visible from the request's current module/import
	// context. It is used for module identity and declaration visibility checks.
	module *symbols.Module

	// isForeignModule is true when module is not the cursor's enclosing module.
	// Private symbols from foreign modules must be hidden from completion output.
	isForeignModule bool

	// moduleOnly marks submodules that should be offered only as module path
	// completions, not as sources of top-level symbols or receiver methods.
	moduleOnly bool

	// currentModule is the exact parsed module declaration fragment containing
	// the completion cursor. It may have the same logical module name as module
	// while still being a different fragment, which matters for @local.
	currentModule *symbols.Module
}

// modulePathMatchesSuffix reports whether importedModule can be addressed by
// suffix from the current scope. The match must start on a C3 module-path
// boundary so an import like `mysdl3` does not satisfy a typed path of `sdl3`.
func modulePathMatchesSuffix(importedModule string, scopedModule string) bool {
	if scopedModule == "" {
		return false
	}

	return importedModule == scopedModule || strings.HasSuffix(importedModule, "::"+scopedModule)
}

// appendModuleCandidate appends modulePath only once while preserving the
// caller's discovery order. The order matters for deterministic completion
// output and keeps existing relative/imported module behavior stable.
func appendModuleCandidate(candidates []symbols.ModulePath, seen map[string]bool, modulePath symbols.ModulePath) []symbols.ModulePath {
	moduleName := modulePath.GetName()
	if seen[moduleName] {
		return candidates
	}

	seen[moduleName] = true
	return append(candidates, modulePath)
}

// modulePathLookupCandidates returns the concrete module paths that can satisfy
// an explicit module reference.
//
// C3 exposes std::core modules through their leaf name in ordinary source, so
// code may write `test::eq`, `string::from_struct`, or `alloc::clone_slice`
// without importing `std::core::test`, `std::core::string`, or
// `std::core::mem::alloc`. The literal path remains the first candidate to
// preserve normal project-module behavior, and language-supplied std aliases are
// considered only for single-segment paths.
func modulePathLookupCandidates(modulePath symbols.ModulePath) []symbols.ModulePath {
	candidates := []symbols.ModulePath{modulePath}
	moduleName := modulePath.GetName()
	if moduleName != "" && !strings.Contains(moduleName, "::") {
		for _, candidate := range stdCoreAliasModuleNames(moduleName) {
			candidates = append(candidates, symbols.NewModulePathFromString(candidate))
		}
	}

	return candidates
}

// stdCoreAliasModuleNames returns canonical stdlib modules that C3 lets source
// address through a single leaf segment.
//
// Most core modules live directly under `std::core`, but memory allocation is a
// nested submodule exposed as `alloc::...` in ordinary code. Keeping that alias
// expansion in one helper lets definition, hover, and completion share the same
// language-level module surface.
func stdCoreAliasModuleNames(moduleName string) []string {
	switch moduleName {
	case "alloc":
		return []string{"std::core::alloc", "std::core::mem::alloc"}
	default:
		return []string{"std::core::" + moduleName}
	}
}

// moduleVisibleFromCompletionScope reports whether module itself may be offered
// or searched from currentModule.
//
// Symbol-level privacy filtering happens later for declarations inside a
// module. Module declarations need the same treatment before they become
// completion items. Private modules remain visible inside their own module
// family so parent modules can discover private child modules and child modules
// can still address private ancestors. They also remain visible through an
// explicit import; that import makes the module name addressable, while
// declaration-level visibility still decides which children can be completed.
func moduleVisibleFromCompletionScope(module *symbols.Module, currentModule *symbols.Module) bool {
	if !module.IsPrivate() {
		return true
	}
	if currentModule == nil {
		return false
	}
	if moduleExplicitlyImportedBy(currentModule, module) {
		return true
	}

	modulePath := module.GetModule()
	currentModulePath := currentModule.GetModule()

	return modulePath.IsSubModuleOf(currentModulePath) || currentModulePath.IsSubModuleOf(modulePath)
}

// moduleInCurrentFamily reports whether module is the current module, a parent
// module, or a submodule of it.
//
// C3 modules in the same parent/child family implicitly import each other, so a
// parent module can name a submodule's public functions and values without an
// explicit import or module path. Bare-scope completion uses this to keep those
// same-family symbols visible while still hiding values from unrelated imported
// modules.
func moduleInCurrentFamily(module *symbols.Module, currentModule *symbols.Module) bool {
	if module == nil || currentModule == nil {
		return false
	}

	modulePath := module.GetModule()
	currentModulePath := currentModule.GetModule()

	return modulePath.GetName() == currentModulePath.GetName() ||
		modulePath.IsSubModuleOf(currentModulePath) ||
		currentModulePath.IsSubModuleOf(modulePath)
}

// findModulesInCompletionScope returns the modules that are visible for a
// completion request using the same module-path, import, implicit-import,
// private-visibility, and module-only rules as findSymbolsInScope.
func (s *Search) findModulesInCompletionScope(params FindSymbolsParams, state *p.ProjectState) []scopedCompletionModule {
	var currentContextModules []symbols.ModulePath
	currentContextModuleSeen := make(map[string]bool)
	var currentModule *symbols.Module
	if params.position.IsSome() {
		// Find current module
		for _, module := range state.GetUnitModulesByDoc(params.docId).Modules() {
			if module.GetDocumentRange().HasPosition(params.position.Get()) {
				// Only include current module in the search if there is no scopedToModule
				if params.scopedToModulePath.IsNone() {
					currentContextModules = appendModuleCandidate(currentContextModules, currentContextModuleSeen, module.GetModule())

					// Also include explicitly imported modules so their symbols
					for _, importedModule := range module.Imports {
						currentContextModules = appendModuleCandidate(currentContextModules, currentContextModuleSeen, symbols.NewModulePathFromString(importedModule))
					}
				}
				currentModule = module
				break
			}
		}
	}

	if params.scopedToModulePath.IsSome() {
		scopedModulePath := params.scopedToModulePath.Get()
		scopedModuleName := scopedModulePath.GetName()

		// We must take into account that scopedModule path might be a partial path module
		if currentModule != nil {
			for _, importedModule := range currentModule.Imports {
				if modulePathMatchesSuffix(importedModule, scopedModuleName) {
					currentContextModules = appendModuleCandidate(currentContextModules, currentContextModuleSeen, symbols.NewModulePathFromString(importedModule))
				}
			}

			currentModulePath := currentModule.GetModuleString()
			if currentModulePath != "" && scopedModuleName != "" && !strings.HasPrefix(scopedModuleName, currentModulePath+"::") {
				currentContextModules = appendModuleCandidate(currentContextModules, currentContextModuleSeen, symbols.NewModulePathFromString(currentModulePath+"::"+scopedModuleName))
			}
		}

		for _, candidate := range modulePathLookupCandidates(scopedModulePath) {
			currentContextModules = appendModuleCandidate(currentContextModules, currentContextModuleSeen, candidate)
		}
	}

	// -------------------------------------
	// Modules where we can extract symbols
	// -------------------------------------
	modulesToLook := []*symbols.Module{}
	moduleOnly := make(map[string]bool)
	if params.scopedToModulePath.IsSome() {
		acceptedModules := make(map[string]bool)
		for _, modulePath := range currentContextModules {
			acceptedModules[modulePath.GetName()] = true
		}

		modulesToLookByName := make(map[string]*symbols.Module)
		for _, module := range state.GetCanonicalModules(params.docId) {
			if acceptedModules[module.GetModuleString()] {
				modulesToLookByName[module.GetModuleString()] = module
				continue
			}

			for _, modulePath := range currentContextModules {
				if module.GetModuleString() != modulePath.GetName() && module.GetModule().IsSubModuleOf(modulePath) {
					if _, exactMatch := modulesToLookByName[module.GetModuleString()]; !exactMatch {
						modulesToLook = append(modulesToLook, module)
					}
					moduleOnly[module.GetModuleString()] = true
					break
				}
			}
		}
		for _, module := range state.GetCanonicalModules(params.docId) {
			if modulesToLookByName[module.GetModuleString()] != nil {
				modulesToLook = append(modulesToLook, module)
			}
		}
	} else {
		modulesToLook = s.implicitImportedParsedModules(
			state,
			currentContextModules,
			option.None[string](),
			params.docId,
		)
	}

	scopedModules := make([]scopedCompletionModule, 0, len(modulesToLook))
	for _, module := range modulesToLook {
		if !moduleVisibleFromCompletionScope(module, currentModule) {
			continue
		}
		scopedModules = append(scopedModules, scopedCompletionModule{
			module:          module,
			isForeignModule: currentModule == nil || module.GetModuleString() != currentModule.GetModuleString(),
			moduleOnly:      moduleOnly[module.GetModuleString()],
			currentModule:   currentModule,
		})
	}

	return scopedModules
}

func declarationVisibleFromCompletionScope(symbol symbols.Indexable, scopedModule scopedCompletionModule) bool {
	return visibleDeclaration(symbol, scopedModule.currentModule)
}

// moduleExplicitlyImportedBy reports whether importedModule is one of the
// module paths written in currentModule's import declarations.
//
// Imported enum members are legal bare values in C3 source, but implicitly
// reachable modules should not dump their enum values into every completion
// list. This helper keeps that distinction local to completion scope assembly.
func moduleExplicitlyImportedBy(currentModule *symbols.Module, importedModule *symbols.Module) bool {
	if currentModule == nil || importedModule == nil {
		return false
	}

	importedModuleName := importedModule.GetModuleString()
	for _, importPath := range currentModule.Imports {
		if modulePathMatchesSuffix(importPath, importedModuleName) || modulePathMatchesSuffix(importedModuleName, importPath) {
			return true
		}
	}

	return false
}

// Returns all symbols in scope.
// Detail: StructMembers and Enumerables are inlined
func (s *Search) findSymbolsInScope(params FindSymbolsParams, state *p.ProjectState) []symbols.Indexable {
	var symbolsCollection []symbols.Indexable

	for _, scopedModule := range s.findModulesInCompletionScope(params, state) {
		module := scopedModule.module
		isForeignModule := scopedModule.isForeignModule
		isCurrentDocumentModule := module.GetDocumentURI() == params.docId
		// A parent/child submodule of the current module is implicitly imported in
		// C3, so its public functions and values are reachable unqualified. Only
		// modules outside the current module family (reached via an explicit import
		// of an unrelated module) hide their values behind a module path.
		hideForeignValuesInBareScope := params.scopedToModulePath.IsNone() && isForeignModule && !params.includeReceiverMethods && !moduleInCurrentFamily(module, scopedModule.currentModule)

		// Only include Module itself, when text is not already prepended with same module name
		isAlreadyPrepended := params.scopedToModulePath.IsNone() ||
			(params.scopedToModulePath.IsSome() && module.GetName() != params.scopedToModulePath.Get().GetName() && !strings.HasSuffix(module.GetName(), params.scopedToModulePath.Get().GetName()))

		if isAlreadyPrepended {
			symbolsCollection = append(symbolsCollection, module)
		}

		if scopedModule.moduleOnly {
			continue
		}

		for _, variable := range module.Variables {
			if hideForeignValuesInBareScope {
				continue
			}
			if !declarationVisibleFromCompletionScope(variable, scopedModule) {
				continue
			}
			symbolsCollection = append(symbolsCollection, variable)
		}
		for _, enum := range module.Enums {
			if !declarationVisibleFromCompletionScope(enum, scopedModule) {
				continue
			}
			symbolsCollection = append(symbolsCollection, enum)
			// Only inline enumerators when not scoped to an explicit module path.
			// When the user writes "some_module::", they want top-level enum type (eg. Foo),
			// not individual enum values (ONE, TWO). Enum values are accessed
			// via the enum type (e.g. Foo.ONE).
			if params.scopedToModulePath.IsNone() && (!isForeignModule || moduleExplicitlyImportedBy(scopedModule.currentModule, module)) {
				for _, enumerable := range enum.GetEnumerators() {
					symbolsCollection = append(symbolsCollection, enumerable)
				}
			}
		}
		for _, constDef := range module.ConstDefs {
			if !declarationVisibleFromCompletionScope(constDef, scopedModule) {
				continue
			}
			symbolsCollection = append(symbolsCollection, constDef)
		}
		for _, strukt := range module.Structs {
			if !declarationVisibleFromCompletionScope(strukt, scopedModule) {
				continue
			}
			symbolsCollection = append(symbolsCollection, strukt)
		}
		for _, bitstruct := range module.Bitstructs {
			if !declarationVisibleFromCompletionScope(bitstruct, scopedModule) {
				continue
			}
			symbolsCollection = append(symbolsCollection, bitstruct)
		}
		for _, def := range module.Defs {
			if !declarationVisibleFromCompletionScope(def, scopedModule) {
				continue
			}
			symbolsCollection = append(symbolsCollection, def)
		}
		for _, distinct := range module.Distincts {
			if !declarationVisibleFromCompletionScope(distinct, scopedModule) {
				continue
			}
			symbolsCollection = append(symbolsCollection, distinct)
		}
		for _, fault := range module.Faults {
			if !declarationVisibleFromCompletionScope(fault, scopedModule) {
				continue
			}
			if fault.GetName() != "" {
				symbolsCollection = append(symbolsCollection, fault)
			}
			// Current C3 faultdefs are anonymous containers around module-level
			// constants. Surface the constants directly, including after explicit
			// module paths, and keep the anonymous grouping node internal.
			if !hideForeignValuesInBareScope && (params.scopedToModulePath.IsNone() || fault.GetName() == "") {
				for _, constant := range fault.GetConstants() {
					symbolsCollection = append(symbolsCollection, constant)
				}
			}
		}
		for _, interfaces := range module.Interfaces {
			if !declarationVisibleFromCompletionScope(interfaces, scopedModule) {
				continue
			}
			symbolsCollection = append(symbolsCollection, interfaces)
		}

		for _, function := range module.ChildrenFunctions {
			includeFunctionCompletion := params.includeReceiverMethods || function.FunctionType() != symbols.Method
			if !declarationVisibleFromCompletionScope(function, scopedModule) {
				continue
			}
			if includeFunctionCompletion && !hideForeignValuesInBareScope {
				symbolsCollection = append(symbolsCollection, function)
			}

			// Only inspect function bodies in the active document. Module-level
			// symbols from same-module files are visible, but local variables are
			// scoped by file ranges; using only line/column against another document
			// can leak unrelated locals such as another method's `self`.
			if params.scopedToModulePath.IsNone() && !isForeignModule && isCurrentDocumentModule && params.position.IsSome() && function.GetDocumentURI() == params.docId && function.GetDocumentRange().HasPosition(params.position.Get()) {
				for _, variable := range function.Variables {
					s.logger.Debug(fmt.Sprintf("Checking %s variable:", variable.GetName()))
					declarationPosition := variable.GetIdRange().End
					if declarationPosition.Line > uint(params.position.Get().Line) ||
						(declarationPosition.Line == uint(params.position.Get().Line) && declarationPosition.Character > uint(params.position.Get().Character)) {
						continue
					}

					symbolsCollection = append(symbolsCollection, variable)
				}
			}
		}
	}

	return symbolsCollection
}
