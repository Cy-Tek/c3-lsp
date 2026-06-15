package search

import (
	"strings"

	"github.com/pherrymason/c3-lsp/internal/lsp/project_state"
	"github.com/pherrymason/c3-lsp/internal/lsp/search_params"
	"github.com/pherrymason/c3-lsp/pkg/option"
	"github.com/pherrymason/c3-lsp/pkg/symbols"
)

// currentModuleForSearchParams returns the parsed module declaration fragment
// that owns a semantic lookup request.
//
// Visibility depends on the requester's exact module fragment: @private checks
// the logical module name, while @local checks the declaration fragment ID. The
// helper keeps that lookup centralized so definition, completion, references,
// and rename apply the same visibility envelope.
func currentModuleForSearchParams(searchParams search_params.SearchParams, state *project_state.ProjectState) *symbols.Module {
	docId := searchParams.DocId()
	if docId.IsNone() {
		return nil
	}

	unitModules := state.GetUnitModulesByDoc(docId.Get())
	if unitModules == nil {
		return nil
	}

	position := searchParams.SymbolPosition()
	for _, module := range unitModules.Modules() {
		if module.GetDocumentRange().HasPosition(position) {
			return module
		}
	}

	moduleName := searchParams.ModulePathInCursor().GetName()
	if moduleName == "" {
		moduleName = unitModules.FindContextModuleInCursorPosition(position)
	}
	if moduleName == "" {
		return nil
	}

	return unitModules.Get(moduleName)
}

// moduleDeclarationAtPosition returns the module declaration whose identifier
// range contains position. Syntactic module declaration identifiers should stay
// module references even when a same-name value exists in that module.
func moduleDeclarationAtPosition(docId string, position symbols.Position, state *project_state.ProjectState) option.Option[symbols.Indexable] {
	unitModules := state.GetUnitModulesByDoc(docId)
	if unitModules == nil {
		return option.None[symbols.Indexable]()
	}

	for _, module := range unitModules.Modules() {
		if module.GetIdRange() == module.GetDocumentRange() {
			continue
		}
		if module.GetIdRange().HasPosition(position) {
			return option.Some[symbols.Indexable](module)
		}
	}

	return option.None[symbols.Indexable]()
}

// modulePathReferenceAtPosition resolves a module qualifier token under the
// cursor before normal value lookup runs.
//
// A qualified access such as `logger::log` has a value symbol (`log`) and a
// module path token (`logger`). When the cursor is on the module path token, go
// to definition must return the module declaration rather than a same-name
// variable from that module. The helper checks the source ranges of the module
// path words and searches the canonical module surfaces using both the literal
// path written in source and any resolved import suffix path.
func modulePathReferenceAtPosition(searchParams search_params.SearchParams, position symbols.Position, state *project_state.ProjectState) option.Option[symbols.Indexable] {
	if searchParams.SymbolW().TextRange().HasPosition(position) && !searchParams.SymbolW().IsSeparator() {
		return option.None[symbols.Indexable]()
	}

	moduleWords := searchParams.SymbolW().ModulePath()
	if len(moduleWords) == 0 {
		return option.None[symbols.Indexable]()
	}

	preferredDoc := ""
	if docId := searchParams.DocId(); docId.IsSome() {
		preferredDoc = docId.Get()
	}
	currentModule := currentModuleForSearchParams(searchParams, state)
	resolvedModulePath := searchParams.SymbolW().ResolvedModulePath()
	literalParts := make([]string, 0, len(moduleWords))
	for index, moduleWord := range moduleWords {
		literalParts = append(literalParts, moduleWord.Text())
		if !moduleWord.TextRange().HasPosition(position) {
			continue
		}

		candidateNames := modulePathReferenceCandidates(literalParts, resolvedModulePath, index, currentModule)
		for _, moduleName := range candidateNames {
			if module := visibleModuleOrNamespace(moduleName, preferredDoc, currentModule, state); module.IsSome() {
				return module
			}
		}
	}

	return option.None[symbols.Indexable]()
}

// moduleTokenReferenceAtPosition resolves the base token when the cursor is on
// the left-hand side of a module-qualified expression such as `logger::log`.
//
// SourceCode.SymbolInPosition only records modulePath tokens after scanning
// left from the right-hand symbol. When the cursor sits inside `logger` before
// the `::`, the visible word is the base token itself. Checking for the module
// separator immediately after that token keeps this path constrained to module
// references and prevents ordinary same-name values from being reclassified.
func moduleTokenReferenceAtPosition(searchParams search_params.SearchParams, position symbols.Position, sourceText string, state *project_state.ProjectState) option.Option[symbols.Indexable] {
	if !searchParams.SymbolW().TextRange().HasPosition(position) {
		return option.None[symbols.Indexable]()
	}
	if !wordIsFollowedByModuleSeparator(searchParams, sourceText) {
		return option.None[symbols.Indexable]()
	}

	preferredDoc := ""
	if docId := searchParams.DocId(); docId.IsSome() {
		preferredDoc = docId.Get()
	}
	currentModule := currentModuleForSearchParams(searchParams, state)
	candidateNames := []string{}
	if prefix := modulePrefixEndingAtToken(searchParams, sourceText); prefix != "" && prefix != searchParams.Symbol() {
		prefixParts := strings.Split(prefix, "::")
		candidateNames = append(candidateNames, modulePathReferenceCandidates(prefixParts, nil, len(prefixParts)-1, currentModule)...)
	}
	candidateNames = append(candidateNames, moduleTokenReferenceCandidates(searchParams.Symbol(), currentModule)...)
	for _, moduleName := range candidateNames {
		if module := visibleModuleOrNamespace(moduleName, preferredDoc, currentModule, state); module.IsSome() {
			return module
		}
	}

	return option.None[symbols.Indexable]()
}

// visibleModuleOrNamespace resolves moduleName to either an exact canonical
// module or a synthetic namespace backed by the nearest visible child module.
//
// C3 stdlib files commonly declare leaf modules such as
// `std::collections::list` without separate `std` or `std::collections`
// declarations. Source still treats those prefixes as meaningful module
// namespaces in import and qualified paths. Returning a namespace Module with
// the requested name keeps hover text precise while borrowing the child module's
// source range so definition requests have a stable location.
func visibleModuleOrNamespace(moduleName string, preferredDoc string, currentModule *symbols.Module, state *project_state.ProjectState) option.Option[symbols.Indexable] {
	var namespaceChild *symbols.Module
	namespaceScore := 0
	namespacePath := symbols.NewModulePathFromString(moduleName)

	for _, module := range state.GetCanonicalModules(preferredDoc) {
		if !moduleVisibleFromCompletionScope(module, currentModule) {
			continue
		}
		if module.GetName() == moduleName {
			return option.Some[symbols.Indexable](module)
		}
		if !module.GetModule().IsSubModuleOf(namespacePath) {
			continue
		}

		score := strings.Count(module.GetName(), "::")
		if namespaceChild == nil || score < namespaceScore || (score == namespaceScore && module.GetName() < namespaceChild.GetName()) {
			namespaceChild = module
			namespaceScore = score
		}
	}

	if namespaceChild == nil {
		return option.None[symbols.Indexable]()
	}

	namespace := symbols.NewModule(
		moduleName,
		namespaceChild.GetDocumentURI(),
		namespaceChild.GetIdRange(),
		namespaceChild.GetDocumentRange(),
	)
	return option.Some[symbols.Indexable](namespace)
}

// wordIsFollowedByModuleSeparator reports whether the word under the cursor is
// immediately followed by the `::` module separator in source.
func wordIsFollowedByModuleSeparator(searchParams search_params.SearchParams, sourceText string) bool {
	endIndex := searchParams.SymbolW().TextRange().End.IndexIn(sourceText)
	if endIndex > len(sourceText) {
		return false
	}

	return strings.HasPrefix(sourceText[endIndex:], "::")
}

// modulePrefixEndingAtToken returns the full module prefix that ends at the
// token under the cursor.
//
// SourceCode.SymbolInPosition reports the token itself when the cursor is on an
// intermediate qualifier, such as `collections` in
// `std::collections::list`. The token is still followed by `::`, so the module
// token path is responsible for recovering the already-written left prefix
// before resolving the namespace.
func modulePrefixEndingAtToken(searchParams search_params.SearchParams, sourceText string) string {
	wordRange := searchParams.SymbolW().TextRange()
	startIndex := wordRange.Start.IndexIn(sourceText)
	endIndex := wordRange.End.IndexIn(sourceText)
	if startIndex < 0 || endIndex > len(sourceText) || startIndex > endIndex {
		return ""
	}

	prefixStart := startIndex
	for prefixStart >= 2 && sourceText[prefixStart-2:prefixStart] == "::" {
		identifierEnd := prefixStart - 2
		identifierStart := identifierEnd
		for identifierStart > 0 && isIdentifierByte(sourceText[identifierStart-1]) {
			identifierStart--
		}
		if identifierStart == identifierEnd {
			break
		}
		prefixStart = identifierStart
	}

	return sourceText[prefixStart:endIndex]
}

// moduleTokenReferenceCandidates builds module names for the token before a
// module separator, including current-module-relative children and imported
// suffixes such as `io` for an import of `std::io`.
func moduleTokenReferenceCandidates(moduleToken string, currentModule *symbols.Module) []string {
	candidates := []string{}
	seen := make(map[string]bool)
	appendCandidate := func(candidate string) {
		if candidate == "" || seen[candidate] {
			return
		}
		seen[candidate] = true
		candidates = append(candidates, candidate)
	}

	appendCandidate(moduleToken)
	for _, candidate := range stdCoreAliasModuleNames(moduleToken) {
		appendCandidate(candidate)
	}
	if currentModule == nil {
		return candidates
	}

	currentModuleName := currentModule.GetName()
	if currentModuleName != "" {
		appendCandidate(currentModuleName + "::" + moduleToken)
	}
	for _, imported := range currentModule.Imports {
		if imported == moduleToken || strings.HasSuffix(imported, "::"+moduleToken) {
			appendCandidate(imported)
		}
	}

	return candidates
}

// modulePathReferenceCandidates returns module names worth checking for a
// qualifier segment, preserving the most specific source-facing candidates
// first and then the imported fully resolved path when one exists.
func modulePathReferenceCandidates(literalParts []string, resolvedModulePath []string, selectedIndex int, currentModule *symbols.Module) []string {
	candidates := []string{}
	seen := make(map[string]bool)
	appendCandidate := func(candidate string) {
		if candidate == "" || seen[candidate] {
			return
		}
		seen[candidate] = true
		candidates = append(candidates, candidate)
	}

	literalPath := strings.Join(literalParts, "::")
	appendCandidate(literalPath)
	if !strings.Contains(literalPath, "::") {
		for _, candidate := range stdCoreAliasModuleNames(literalPath) {
			appendCandidate(candidate)
		}
	}
	if currentModule != nil {
		currentModuleName := currentModule.GetName()
		if currentModuleName != "" {
			appendCandidate(currentModuleName + "::" + literalPath)
		}
	}

	if len(resolvedModulePath) > 0 {
		if selectedIndex == len(literalParts)-1 {
			appendCandidate(strings.Join(resolvedModulePath, "::"))
		} else {
			prefixLength := len(resolvedModulePath) - len(literalParts) + selectedIndex + 1
			if prefixLength > 0 && prefixLength <= len(resolvedModulePath) {
				appendCandidate(strings.Join(resolvedModulePath[:prefixLength], "::"))
			}
		}
	}

	return candidates
}

// visibleDeclaration reports whether symbol can be used from currentModule.
//
// The policy mirrors C3 visibility:
//   - public declarations are visible once the module is reachable;
//   - @private declarations are visible inside the same logical module;
//   - @private declarations are also visible when the current module imports
//     the target module with @public;
//   - @local declarations are visible only from the same module declaration
//     fragment and are never widened by import attributes.
func visibleDeclaration(symbol symbols.Indexable, currentModule *symbols.Module) bool {
	if symbol.IsLocal() {
		return currentModule != nil &&
			symbol.GetModuleDeclarationID() != "" &&
			symbol.GetModuleDeclarationID() == currentModule.GetModuleDeclarationID()
	}

	if symbol.IsPrivate() {
		if currentModule == nil {
			return false
		}
		if symbol.GetModuleString() == currentModule.GetModuleString() {
			return true
		}
		return currentModule.ImportExposesPrivateFrom(symbol.GetModule())
	}

	return true
}

// visibleOption returns None when symbol is hidden from currentModule.
func visibleOption(symbol symbols.Indexable, currentModule *symbols.Module) option.Option[symbols.Indexable] {
	if !visibleDeclaration(symbol, currentModule) {
		return option.None[symbols.Indexable]()
	}

	return option.Some(symbol)
}
