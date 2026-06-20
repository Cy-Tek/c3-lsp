package search

import (
	"fmt"
	"sort"
	"strings"

	"github.com/pherrymason/c3-lsp/internal/lsp/project_state"
	l "github.com/pherrymason/c3-lsp/internal/lsp/project_state"
	"github.com/pherrymason/c3-lsp/internal/lsp/search_params"
	"github.com/pherrymason/c3-lsp/pkg/c3"
	"github.com/pherrymason/c3-lsp/pkg/document"
	"github.com/pherrymason/c3-lsp/pkg/option"
	"github.com/pherrymason/c3-lsp/pkg/symbols"
	"github.com/pherrymason/c3-lsp/pkg/symbols_table"
	"github.com/pherrymason/c3-lsp/pkg/utils"
	"github.com/tliron/commonlog"
	protocol "github.com/tliron/glsp/protocol_3_16"
)

type Search struct {
	debugEnabled bool
	logger       commonlog.Logger
}

func NewSearch(logger commonlog.Logger, debugEnabled bool) Search {
	return Search{
		debugEnabled: debugEnabled,
		logger:       logger,
	}
}

func (s *Search) debug(message string, debugger FindDebugger) {
	if !s.debugEnabled {
		return
	}

	maxo := utils.Min(debugger.depth, 20)
	prep := "|" + strings.Repeat(".", maxo)
	if debugger.depth > 8 {
		prep = fmt.Sprintf("%s (%d)", prep, debugger.depth)
	}

	s.logger.Debug(fmt.Sprintf("%s %s", prep, message))
}

func (self Search) FindSymbolDeclarationInWorkspace(
	docId string,
	position symbols.Position,
	state *l.ProjectState,
) option.Option[symbols.Indexable] {

	doc := state.GetDocument(docId)
	if doc.SourceCode.PositionIsPastLastLine(position) {
		return option.None[symbols.Indexable]()
	}

	if moduleDeclaration := moduleDeclarationAtPosition(docId, position, state); moduleDeclaration.IsSome() {
		return moduleDeclaration
	}

	if initializerMember := self.findInitializerMemberDeclaration(doc, position, state); initializerMember.IsSome() {
		return initializerMember
	}

	searchParams := search_params.BuildSearchBySymbolUnderCursor(
		doc,
		*state.GetUnitModulesByDoc(doc.URI),
		position,
	)
	if moduleReference := modulePathReferenceAtPosition(searchParams, position, state); moduleReference.IsSome() {
		return moduleReference
	}
	if moduleReference := moduleTokenReferenceAtPosition(searchParams, position, doc.SourceCode.Text, state); moduleReference.IsSome() {
		return moduleReference
	}
	if !searchParams.HasAccessPath() {
		if enumMember := self.findExpectedEnumArgumentMemberDeclaration(doc, position, searchParams.Symbol(), state); enumMember.IsSome() {
			return enumMember
		}
	}

	searchResult := self.findClosestSymbolDeclaration(searchParams, state, FindDebugger{enabled: self.debugEnabled, depth: 0})
	if !searchParams.HasAccessPath() {
		if lexicalSymbol := self.preferredLexicalLocalVariable(
			doc,
			position,
			state,
			searchParams.Symbol(),
			searchResult.result,
			FindDebugger{enabled: self.debugEnabled, depth: 0},
		); lexicalSymbol.IsSome() {
			return lexicalSymbol
		}
	}
	if searchResult.result.IsSome() {
		return option.Some(self.refineFoundSymbol(
			searchResult.result.Get(),
			doc,
			state,
			position,
			FindDebugger{enabled: self.debugEnabled, depth: 0},
		))
	}
	if c3.IsLanguageKeyword(searchParams.Symbol()) {
		return searchResult.result
	}
	if recoveredSymbol := self.findSymbolDeclarationWithRecoveredStatement(doc, position, state, FindDebugger{enabled: self.debugEnabled, depth: 0}); recoveredSymbol.IsSome() {
		return recoveredSymbol
	}

	return searchResult.result
}

// FindSymbolDeclarationsInWorkspace returns one or more useful definition
// targets for the symbol at position.
//
// Most C3 identifiers should still resolve to a single declaration through
// FindSymbolDeclarationInWorkspace. The multi-target path is reserved for
// genuinely ambiguous bare enum members, where several visible enum types expose
// the same member name and no call-signature expected type can disambiguate the
// reference.
func (self Search) FindSymbolDeclarationsInWorkspace(
	docId string,
	position symbols.Position,
	state *l.ProjectState,
) []symbols.Indexable {
	doc := state.GetDocument(docId)
	if doc.SourceCode.PositionIsPastLastLine(position) {
		return nil
	}

	if moduleDeclaration := moduleDeclarationAtPosition(docId, position, state); moduleDeclaration.IsSome() {
		return []symbols.Indexable{moduleDeclaration.Get()}
	}

	if initializerMember := self.findInitializerMemberDeclaration(doc, position, state); initializerMember.IsSome() {
		return []symbols.Indexable{initializerMember.Get()}
	}

	searchParams := search_params.BuildSearchBySymbolUnderCursor(
		doc,
		*state.GetUnitModulesByDoc(doc.URI),
		position,
	)
	if moduleReference := modulePathReferenceAtPosition(searchParams, position, state); moduleReference.IsSome() {
		return []symbols.Indexable{moduleReference.Get()}
	}
	if moduleReference := moduleTokenReferenceAtPosition(searchParams, position, doc.SourceCode.Text, state); moduleReference.IsSome() {
		return []symbols.Indexable{moduleReference.Get()}
	}
	if !searchParams.HasAccessPath() {
		if enumMember := self.findExpectedEnumArgumentMemberDeclaration(doc, position, searchParams.Symbol(), state); enumMember.IsSome() {
			return []symbols.Indexable{enumMember.Get()}
		}
		enumMembers := self.findVisibleEnumMemberDeclarations(doc, position, searchParams.Symbol(), state)
		if len(enumMembers) > 1 {
			return enumMembers
		}
	}

	if symbol := self.FindSymbolDeclarationInWorkspace(docId, position, state); symbol.IsSome() {
		return []symbols.Indexable{symbol.Get()}
	}

	return nil
}

// findVisibleEnumMemberDeclarations returns every visible enum member matching
// memberName in the cursor's scope. It is used only for LSP definition fan-out
// when no stronger semantic context selected a single enum type.
func (self Search) findVisibleEnumMemberDeclarations(
	doc *document.Document,
	position symbols.Position,
	memberName string,
	state *l.ProjectState,
) []symbols.Indexable {
	if memberName == "" {
		return nil
	}

	scopeSymbols := self.findSymbolsInScope(FindSymbolsParams{
		docId:              doc.URI,
		scopedToModulePath: option.None[symbols.ModulePath](),
		position:           option.Some(position),
	}, state)
	matches := []symbols.Indexable{}
	seen := make(map[string]bool)
	for _, candidate := range scopeSymbols {
		enumerator, ok := candidate.(*symbols.Enumerator)
		if !ok || enumerator.GetName() != memberName {
			continue
		}

		idRange := enumerator.GetIdRange()
		key := fmt.Sprintf(
			"%s:%d:%d:%d:%d",
			enumerator.GetFQN(),
			idRange.Start.Line,
			idRange.Start.Character,
			idRange.End.Line,
			idRange.End.Character,
		)
		if seen[key] {
			continue
		}
		seen[key] = true
		matches = append(matches, enumerator)
	}

	sort.Slice(matches, func(i, j int) bool {
		if matches[i].GetModuleString() == matches[j].GetModuleString() {
			if enumI, okI := matches[i].(*symbols.Enumerator); okI {
				if enumJ, okJ := matches[j].(*symbols.Enumerator); okJ && enumI.GetEnumName() != enumJ.GetEnumName() {
					return enumI.GetEnumName() < enumJ.GetEnumName()
				}
			}
			return matches[i].GetDocumentURI() < matches[j].GetDocumentURI()
		}
		return matches[i].GetModuleString() < matches[j].GetModuleString()
	})

	return matches
}

func (s *Search) FindHoverInformation(docURI string, params *protocol.HoverParams, state *project_state.ProjectState) option.Option[protocol.Hover] {
	doc := state.GetDocument(docURI)
	pos := symbols.NewPositionFromLSPPosition(params.Position)
	if doc.SourceCode.PositionIsPastLastLine(pos) {
		return option.None[protocol.Hover]()
	}

	search := search_params.BuildSearchBySymbolUnderCursor(
		doc,
		*state.GetUnitModulesByDoc(doc.URI),
		pos,
	)

	if moduleDeclaration := moduleDeclarationAtPosition(docURI, pos, state); moduleDeclaration.IsSome() {
		return hoverForSymbol(moduleDeclaration.Get())
	}
	if moduleReference := modulePathReferenceAtPosition(search, pos, state); moduleReference.IsSome() {
		return hoverForSymbol(moduleReference.Get())
	}
	if moduleReference := moduleTokenReferenceAtPosition(search, pos, doc.SourceCode.Text, state); moduleReference.IsSome() {
		return hoverForSymbol(moduleReference.Get())
	}

	if c3.IsLanguageKeyword(search.Symbol()) {
		return option.None[protocol.Hover]()
	}

	foundSymbolOption := s.findClosestSymbolDeclaration(search, state, FindDebugger{depth: 0})
	if !search.HasAccessPath() {
		if lexicalSymbol := s.preferredLexicalLocalVariable(
			doc,
			pos,
			state,
			search.Symbol(),
			foundSymbolOption.result,
			FindDebugger{depth: 0},
		); lexicalSymbol.IsSome() {
			return hoverForSymbol(lexicalSymbol.Get())
		}
	}
	if foundSymbolOption.IsNone() {
		if recoveredSymbol := s.findSymbolDeclarationWithRecoveredStatement(doc, pos, state, FindDebugger{depth: 0}); recoveredSymbol.IsSome() {
			return hoverForSymbol(recoveredSymbol.Get())
		}
		return option.None[protocol.Hover]()
	}

	foundSymbol := s.refineFoundSymbol(foundSymbolOption.Get(), doc, state, pos, FindDebugger{depth: 0})

	return hoverForSymbol(foundSymbol)
}

// findSymbolDeclarationWithRecoveredStatement retries a failed symbol lookup in
// an isolated speculative document where the current incomplete statement has
// been made parseable. Completion, hover, and definition all depend on local
// scopes surviving while the user is mid-expression; sharing this recovery keeps
// those features from diverging.
func (s Search) findSymbolDeclarationWithRecoveredStatement(
	doc *document.Document,
	position symbols.Position,
	state *l.ProjectState,
	debugger FindDebugger,
) option.Option[symbols.Indexable] {
	recoveredDoc, recoveredPosition, recoveredState := s.retryWithRecoveredStatement(doc, position, state)
	if recoveredDoc == nil || recoveredState == nil {
		return option.None[symbols.Indexable]()
	}

	recoveredModules := recoveredState.GetUnitModulesByDoc(doc.URI)
	if recoveredModules == nil {
		return option.None[symbols.Indexable]()
	}

	searchParams := search_params.BuildSearchBySymbolUnderCursor(
		recoveredDoc,
		*recoveredModules,
		recoveredPosition,
	)
	searchResult := s.findClosestSymbolDeclaration(searchParams, recoveredState, debugger.goIn())
	if searchResult.result.IsNone() {
		return option.None[symbols.Indexable]()
	}

	return option.Some(s.refineFoundSymbol(
		searchResult.result.Get(),
		recoveredDoc,
		recoveredState,
		recoveredPosition,
		debugger.goIn(),
	))
}

// preferredLexicalLocalVariable returns a request-local declaration recovered
// from the current textual function when it is closer to the cursor than the
// parser-backed result, or when parser-backed lookup found nothing. This keeps
// hover and definition stable while a broken expression makes tree-sitter lose
// the current function or over-extend an earlier sibling function range.
func (s Search) preferredLexicalLocalVariable(
	doc *document.Document,
	position symbols.Position,
	state *l.ProjectState,
	symbolName string,
	found option.Option[symbols.Indexable],
	debugger FindDebugger,
) option.Option[symbols.Indexable] {
	lexicalVariable := s.lexicalLocalVariableDeclarationForBareIdentifier(doc, position, state, symbolName)
	if lexicalVariable.IsNone() {
		return option.None[symbols.Indexable]()
	}

	lexical := lexicalVariable.Get()
	if found.IsSome() {
		foundSymbol := found.Get()
		if foundSymbol.GetIdRange() == lexical.GetIdRange() {
			return option.None[symbols.Indexable]()
		}
		if !positionAfter(lexical.GetIdRange().Start, foundSymbol.GetIdRange().Start) {
			return option.None[symbols.Indexable]()
		}
	}
	if !positionAfter(position, lexical.GetIdRange().Start) {
		return option.None[symbols.Indexable]()
	}

	return option.Some(s.refineFoundSymbol(lexical, doc, state, position, debugger))
}

// hoverForSymbol builds the protocol hover shared by normal symbol lookup and
// syntax-level module references.
//
// All symbol implementations already expose their display form through
// GetHoverInfo. Keeping hover construction in one helper lets module declaration
// hovers and value hovers stay protocol-compatible while sharing the same
// formatting path.
func hoverForSymbol(foundSymbol symbols.Indexable) option.Option[protocol.Hover] {
	return option.Some(protocol.Hover{
		Contents: protocol.MarkupContent{
			Kind:  protocol.MarkupKindMarkdown,
			Value: foundSymbol.GetHoverInfo() + hoverDocCommentMarkdown(foundSymbol),
		},
	})
}

// hoverDocCommentMarkdown formats a symbol's parsed C3 documentation for
// protocol hovers. Symbols without a doc comment keep the historic one-line
// hover text, while documented declarations append the same markdown body used
// by completion and server-side hover responses.
func hoverDocCommentMarkdown(foundSymbol symbols.Indexable) string {
	docComment := foundSymbol.GetDocComment()
	if docComment == nil {
		return ""
	}

	rendered := docComment.DisplayBodyWithContracts()
	if rendered == "" {
		return ""
	}

	return "\n\n" + rendered
}

// Finds the closest selectedSymbol based on current scope.
// If not present in current Scope:
// - Search in files of same module
// - SearchParams in imported files (TODO)
// - SearchParams in global symbols in workspace
func (self Search) findClosestSymbolDeclaration(searchParams search_params.SearchParams, state *l.ProjectState, debugger FindDebugger) SearchResult {
	searchResult := NewSearchResult(searchParams.TrackTraversedModules())
	currentModule := currentModuleForSearchParams(searchParams, state)
	if c3.IsLanguageKeyword(searchParams.Symbol()) {
		self.debug("Ignore because C3 keyword", debugger)
		return NewSearchResultEmpty(searchParams.TrackTraversedModules())
	}

	self.debug(fmt.Sprintf("findClosestSymbolDeclaration on doc %s: %s: %s", searchParams.DocId(), searchParams.ModuleInCursor(), searchParams.Symbol()), debugger)

	// Check if there's parent contextual information in searchParams
	if searchParams.HasAccessPath() {
		// Going from here, search should not limit to root search
		symbolResult := self.findInParentSymbols(searchParams, state, debugger)
		//if symbolResult.IsSome() {
		return symbolResult
		//}
	}

	if searchParams.LimitsSearchInModule() {
		/*searchInSpecificModule := search_params.NewSearchParamsBuilder().
		WithSymbolWord(searchParams.SymbolW()).
		LimitedToModule(searchParams.LimitToModule()).
		WithoutDoc().
		Build()
		*/
		//searchResult := l.findSymbolDeclarationInModule(searchParams, searchParams.LimitToModule().Get(), debugger.goIn())
		searchResult := self.strictFindSymbolDeclarationInModule(searchParams, searchParams.LimitToModule().Get(), state, debugger.goIn())
		if searchResult.IsSome() {
			return searchResult
		}

		relativeModule := relativeLimitModuleCandidate(searchParams)
		if relativeModule.IsSome() {
			searchResult = self.strictFindSymbolDeclarationInModule(searchParams, relativeModule.Get(), state, debugger.goIn())
			if searchResult.IsSome() {
				return searchResult
			}
		}

		return searchResult
	}

	// Important, when depth ==0 we really need to transmit to only search into root from here, even if we go multiple levels deep.

	//docIdOption := searchParams.DocId()
	var collectionParsedModules []symbols_table.UnitModules
	if searchParams.LimitSearchToDoc() {
		docIdOption := searchParams.DocId()
		docId := docIdOption.Get()
		parsedModules := state.GetUnitModulesByDoc(docId)
		if parsedModules == nil {
			return searchResult
		}

		collectionParsedModules = append(collectionParsedModules, *parsedModules)

		for oDocId, parsedModules := range state.GetAllUnitModules() {
			if docId == oDocId {
				continue
			}

			for _, scope := range parsedModules.Modules() {
				if scope.GetModule().GetName() == searchParams.ModulePathInCursor().GetName() {
					collectionParsedModules = append(collectionParsedModules, parsedModules)
				} else if scope.GetModule().IsImplicitlyImported(searchParams.ModulePathInCursor()) {
					collectionParsedModules = append(collectionParsedModules, parsedModules)
				}
			}
		}
	} else {
		searchInModule := searchParams.ModulePathInCursor()
		if searchParams.LimitsSearchInModule() {
			searchInModule = searchParams.LimitToModule().Get()
		}

		// Doc id not specified, search by module. Collect scope belonging to same module as searchParams.module
		for docId, parsedModules := range state.GetAllUnitModules() {
			if searchParams.ShouldExcludeDocId(docId) {
				continue
			}

			for _, scope := range parsedModules.Modules() {
				if scope.GetModule().IsImplicitlyImported(searchInModule) {
					collectionParsedModules = append(collectionParsedModules, parsedModules)
					break
				}
			}
		}
	}

	trackedModules := searchParams.TrackTraversedModules()
	var imports []string
	importsAdded := make(map[string]bool)
	contextModulePath := searchParams.ModulePathInCursor()
	for _, parsedModules := range collectionParsedModules {
		for _, scopedTree := range parsedModules.GetLoadableModules(contextModulePath) {
			scopeMode := searchParams.ScopeMode()
			moduleName := scopedTree.GetModuleString()
			if scopeMode == search_params.InScope {
				docOpt := searchParams.DocId()
				if docOpt.IsSome() {
					if docOpt.Get() != scopedTree.GetDocumentURI() {
						scopeMode = search_params.InModuleRoot
					}
				}
			}
			self.debug(
				fmt.Sprintf("Checking module \"%s\": mode %d, symbol: %s",
					moduleName,
					scopeMode,
					searchParams.Symbol(),
				),
				debugger,
			)

			// Go through every element defined in scopedTree
			identifier, _ := findDeepFirst(
				searchParams.Symbol(),
				searchParams.SymbolPosition(),
				scopedTree,
				0,
				searchParams.IsLimitSearchInScope(),
				scopeMode,
			)

			if identifier != nil {
				if !visibleDeclaration(identifier, currentModule) {
					continue
				}
				searchResult.Set(identifier)
				return searchResult
			}

			// Not found, store imports traversed to avoid checking them again
			for _, imp := range scopedTree.Imports {
				if !importsAdded[imp] {
					importsAdded[imp] = true
					imports = append(imports, imp)
				}
			}
		}
	}
	/*
		if searchParams.ContinueOnModules() {
			// SEARCH ON SAME ContextModulePath, but other files
			// This search should not go through imported modules in those other files
			sb := search_params.NewSearchParamsBuilder().
				WithText(searchParams.SymbolW().Text(), searchParams.SymbolW().TextRange()).
				WithContextModule(searchParams.ContextModulePath()).
				WithoutDoc().
				WithExcludedDocs(searchParams.DocId()).
				WithoutContinueOnModules().
				WithScopeMode(search_params.InModuleRoot) // Document this
			searchInSameModule := sb.Build()

			found := l.findClosestSymbolDeclaration(searchInSameModule, debugger.goIn())
			if found.IsSome() {
				return found
			}
		}*/

	// SEARCH IN IMPORTED MODULES
	if searchParams.LimitSearchToDoc() {
		for _, parsedModules := range collectionParsedModules {
			for _, mod := range parsedModules.Modules() {
				for i := 0; i < len(mod.Imports); i++ {
					searchResult.TrackTraversedModule(mod.Imports[i])
					if !searchParams.TrackTraversedModule(mod.Imports[i]) {
						continue
					}

					module := mod.Imports[i]
					builder := search_params.NewSearchParamsBuilder().
						WithSymbolWord(searchParams.SymbolW()).
						LimitedToModulePath(symbols.NewModulePathFromString(module)).
						WithTrackedModules(trackedModules).
						WithScopeMode(search_params.InModuleRoot) // Document this
					docIdOption := searchParams.DocId()
					if docIdOption.IsSome() {
						builder.WithDocId(docIdOption.Get())
					}
					sp := builder.Build()

					self.debug(fmt.Sprintf("findClosestSymbolDeclaration: search in imported module \"%s\": %s", module, searchParams.Symbol()), debugger)
					symbol := self.strictFindSymbolDeclarationInModule(sp, symbols.NewModulePathFromString(module), state, debugger.goIn())
					if symbol.IsSome() {
						return symbol
					}
				}
			}
		}
	}

	// Last resort, check if any loadable module is compatible with the string being searched
	if /*debugger.depth == 0 &&*/ searchResult.IsNone() {
		moduleMatches := self.findModuleNameInTraversedModules(searchParams, searchResult.traversedModules, state)

		if len(moduleMatches) > 0 {
			searchResult.Set(moduleMatches[0])
		}
	}

	// Not found...
	return searchResult
}

// relativeLimitModuleCandidate returns a module path that may be addressed from
// the current module without an explicit import.
//
// C3 lets code in `app` refer to a child module such as `app::sdl3` as
// `sdl3::symbol`. Completion already surfaces those children by relative name;
// hover and definition search use this helper to build the same current-module
// prefix after the literal module path has failed. A single fallback is enough
// because the relative form is anchored to the module containing the cursor.
func relativeLimitModuleCandidate(searchParams search_params.SearchParams) option.Option[symbols.ModulePath] {
	if !searchParams.LimitsSearchInModule() {
		return option.None[symbols.ModulePath]()
	}

	limitedModule := searchParams.LimitToModule().Get()
	limitedModuleName := limitedModule.GetName()
	currentModuleName := searchParams.ModulePathInCursor().GetName()
	if limitedModuleName == "" || currentModuleName == "" {
		return option.None[symbols.ModulePath]()
	}
	if limitedModuleName == currentModuleName || strings.HasPrefix(limitedModuleName, currentModuleName+"::") {
		return option.None[symbols.ModulePath]()
	}

	return option.Some(
		symbols.NewModulePathFromString(currentModuleName + "::" + limitedModuleName),
	)
}

// Search symbols inside a given module
func (l *Search) findSymbolDeclarationInModule(searchParams search_params.SearchParams, moduleToSearch symbols.ModulePath, projState *project_state.ProjectState, debugger FindDebugger) SearchResult {
	searchResult := NewSearchResult(searchParams.TrackTraversedModules())

	for _, moduleCandidate := range modulePathLookupCandidates(moduleToSearch) {
		for docId, modulesByDoc := range projState.GetAllUnitModules() {
			//for _, scope := range modulesByDoc.GetLoadableModules(searchParams.ModulePathInCursor()) {
			for _, scope := range modulesByDoc.GetLoadableModules(moduleCandidate) {
				searchResult.TrackTraversedModule(scope.GetModuleString())

				//if scope.GetModuleString() != expectedModule { // TODO Ignore current doc we are comming from
				//	continue
				//}

				if !searchParams.TrackTraversedModule(scope.GetModuleString()) {
					continue
				}
				l.debug(fmt.Sprintf("findSymbolDeclarationInModule: search symbols in module \"%s\" file \"%s\"", scope.GetModuleString(), docId), debugger)

				sp := search_params.NewSearchParamsBuilder().
					WithSymbolWord(searchParams.SymbolW()).
					WithDocId(docId).
					WithScopeMode(search_params.InModuleRoot).
					WithTrackedModules(searchParams.TrackedModules()).
					Build()

				symbolResult := l.findClosestSymbolDeclaration(
					sp, projState, FindDebugger{depth: debugger.depth + 1})
				l.debug(fmt.Sprintf("end searching symbols in module \"%s\" file \"%s\"", scope.GetModuleString(), docId), debugger)
				if symbolResult.IsSome() {
					return symbolResult
				}
			}
		}
	}

	return searchResult
}

func (l *Search) strictFindSymbolDeclarationInModule(searchParams search_params.SearchParams, moduleToSearch symbols.ModulePath, projState *project_state.ProjectState, debugger FindDebugger) SearchResult {
	searchResult := NewSearchResult(searchParams.TrackTraversedModules())
	currentModule := currentModuleForSearchParams(searchParams, projState)
	results := []struct {
		identifier symbols.Indexable
		score      int
	}{}

	for _, moduleCandidate := range modulePathLookupCandidates(moduleToSearch) {
		for docId, modulesByDoc := range projState.GetAllUnitModules() {
			for _, scope := range modulesByDoc.GetLoadableModules(moduleCandidate) {
				searchResult.TrackTraversedModule(scope.GetModuleString())
				l.debug(fmt.Sprintf("strictFindSymbolDeclarationInModule: search symbols in module \"%s\" file \"%s\"", scope.GetModuleString(), docId), debugger)

				identifier, _ := findDeepFirst(
					searchParams.Symbol(),
					searchParams.SymbolPosition(),
					scope,
					0,
					searchParams.IsLimitSearchInScope(),
					search_params.InModuleRoot,
				)

				if identifier != nil {
					if !visibleDeclaration(identifier, currentModule) {
						continue
					}
					score := 2
					if moduleCandidate.GetName() == scope.GetModule().GetName() {
						score = 100
					}

					results = append(results, struct {
						identifier symbols.Indexable
						score      int
					}{identifier: identifier, score: score})
					//searchResult.Set(identifier)
					//return searchResult
				}
			}
		}
	}

	if len(results) == 0 {
		if searchResult.IsNone() {
			moduleMatches := l.findModuleNameInTraversedModules(searchParams, searchResult.traversedModules, projState)

			if len(moduleMatches) > 0 {
				searchResult.Set(moduleMatches[0])
			}
		}

		return searchResult
	}

	sort.Slice(results, func(i, j int) bool {
		return results[i].score > results[j].score
	})

	searchResult.Set(results[0].identifier)
	return searchResult
}

func (l Search) findModuleNameInTraversedModules(searchParams search_params.SearchParams, traversedModules map[string]bool, projState *project_state.ProjectState) []*symbols.Module {
	matches := []*symbols.Module{}

	// full module name
	if searchParams.HasAccessPath() {
		return matches
	}

	moduleName := searchParams.GetFullQualifiedName()

	for _, parsedModulesByDoc := range projState.GetAllUnitModules() {
		for _, module := range parsedModulesByDoc.Modules() {

			if module.GetName() == moduleName {
				_, ok := traversedModules[moduleName]
				if ok {
					matches = append(matches, module)
				}
			}
		}
	}

	return matches
}

func (s *Search) implicitImportedParsedModules(
	state *l.ProjectState,
	acceptedModulePaths []symbols.ModulePath,
	excludeDocId option.Option[string],
	preferredDoc string,

) []*symbols.Module {
	var collectionModules []*symbols.Module
	for _, scope := range state.GetCanonicalModules(preferredDoc) {
		if excludeDocId.IsSome() && excludeDocId.Get() == scope.GetDocumentURI() {
			continue
		}

		for _, acceptedModule := range acceptedModulePaths {
			if scope.GetModule().IsImplicitlyImported(acceptedModule) {
				collectionModules = append(collectionModules, scope)
				break
			}
		}
	}

	return collectionModules
}
