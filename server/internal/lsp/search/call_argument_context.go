package search

import (
	"strings"

	l "github.com/pherrymason/c3-lsp/internal/lsp/project_state"
	"github.com/pherrymason/c3-lsp/pkg/document"
	"github.com/pherrymason/c3-lsp/pkg/option"
	"github.com/pherrymason/c3-lsp/pkg/symbols"
)

// callArgumentContext describes the callable parameter slot containing a cursor.
//
// The callable is resolved through the same scoped lookup used by initializer
// inference, including receiver-method syntax such as `registry.get_component`.
// argumentIndex is already adjusted for implicit receivers, so it can be used
// directly against Function.GetArguments.
type callArgumentContext struct {
	callable      initializerCallable
	argumentIndex int
	argumentType  symbols.Type
}

// findCallArgumentContextAtCursor resolves the function, macro, or receiver
// method call whose argument contains cursorPosition.
//
// This is intentionally a bounded syntactic pass, not a full expression
// evaluator. It looks for the nearest unmatched call parenthesis, counts
// top-level commas to identify the current argument, then resolves the callee
// through existing scope and receiver-method lookup. The result is suitable for
// context-sensitive completions and definitions where a signature-provided
// expected type can disambiguate otherwise identical bare identifiers.
func (s *Search) findCallArgumentContextAtCursor(
	doc *document.Document,
	cursorPosition symbols.Position,
	state *l.ProjectState,
) (callArgumentContext, bool) {
	source := doc.SourceCode.Text
	cursorOffset := cursorPosition.IndexIn(source)
	if cursorOffset < 0 || cursorOffset > len(source) {
		return callArgumentContext{}, false
	}

	callParenOffset, ok := unmatchedOpenParenBefore(source, cursorOffset)
	if !ok {
		return callArgumentContext{}, false
	}

	callee := calleeBeforeParen(source, callParenOffset)
	if callee == "" {
		return callArgumentContext{}, false
	}

	callable, ok := s.findCallableForInitializer(doc, cursorPosition, callee, state)
	if !ok {
		return callArgumentContext{}, false
	}

	argumentIndex := argumentIndexBeforeCallOffset(source, callParenOffset+1, cursorOffset)
	if callable.hasImplicitReceiver {
		argumentIndex++
	}

	arguments := callable.function.GetArguments()
	if argumentIndex < 0 || argumentIndex >= len(arguments) || arguments[argumentIndex] == nil {
		return callArgumentContext{}, false
	}

	argumentType := arguments[argumentIndex].GetType()
	if argumentType == nil || argumentType.GetName() == "" {
		return callArgumentContext{}, false
	}

	resolvedArgumentType := s.resolveInitializerArgumentType(*argumentType, callable)
	return callArgumentContext{
		callable:      callable,
		argumentIndex: argumentIndex,
		argumentType:  resolvedArgumentType,
	}, true
}

// argumentIndexBeforeCallOffset counts top-level commas between the start of a
// call argument list and offset. Nested delimiters, comments, and string-like
// literals do not advance the index.
func argumentIndexBeforeCallOffset(source string, startOffset int, offset int) int {
	return argumentIndexBeforeInitializer(source, startOffset, offset)
}

// findEnumType resolves expectedType to a visible enum declaration at
// cursorPosition.
//
// Types can arrive with a defining module from indexed symbols or as plain
// source text recovered from a signature. The lookup first honors explicit
// module information, then falls back to the same visible scope search used by
// completion so imported enums behave consistently with ordinary source.
func (s *Search) findEnumType(
	doc *document.Document,
	cursorPosition symbols.Position,
	expectedType symbols.Type,
	state *l.ProjectState,
) (*symbols.Enum, bool) {
	typeName := expectedType.GetName()
	if typeName == "" {
		return nil, false
	}

	scopedModulePath := option.None[symbols.ModulePath]()
	if strings.Contains(typeName, "::") {
		lastSep := strings.LastIndex(typeName, "::")
		scopedModulePath = option.Some(symbols.NewModulePathFromString(typeName[:lastSep]))
		typeName = typeName[lastSep+2:]
	} else if expectedType.GetModule() != "" {
		moduleName := expectedType.GetModule()
		for _, candidate := range state.SearchByFQN(moduleName + "::" + typeName) {
			if enum, ok := candidate.(*symbols.Enum); ok {
				return enum, true
			}
		}
		scopedModulePath = option.Some(symbols.NewModulePathFromString(moduleName))
	}

	scopeSymbols := s.findSymbolsInScope(FindSymbolsParams{
		docId:              doc.URI,
		scopedToModulePath: scopedModulePath,
		position:           option.Some(cursorPosition),
	}, state)

	for _, candidate := range scopeSymbols {
		enum, ok := candidate.(*symbols.Enum)
		if ok && enum.GetName() == typeName {
			return enum, true
		}
	}

	if scopedModulePath.IsSome() {
		scopeSymbols = s.findSymbolsInScope(FindSymbolsParams{
			docId:              doc.URI,
			scopedToModulePath: option.None[symbols.ModulePath](),
			position:           option.Some(cursorPosition),
		}, state)

		for _, candidate := range scopeSymbols {
			enum, ok := candidate.(*symbols.Enum)
			if ok && enum.GetName() == typeName {
				return enum, true
			}
		}
	}

	return nil, false
}

// findExpectedEnumArgumentAtCursor resolves the enum expected by the call
// parameter containing cursorPosition.
func (s *Search) findExpectedEnumArgumentAtCursor(
	doc *document.Document,
	cursorPosition symbols.Position,
	state *l.ProjectState,
) (*symbols.Enum, bool) {
	callContext, ok := s.findCallArgumentContextAtCursor(doc, cursorPosition, state)
	if !ok {
		return nil, false
	}

	return s.findEnumType(doc, cursorPosition, callContext.argumentType, state)
}

// findExpectedEnumArgumentMemberDeclaration resolves a bare enum member under
// the cursor through the expected type of the surrounding call argument.
func (s *Search) findExpectedEnumArgumentMemberDeclaration(
	doc *document.Document,
	cursorPosition symbols.Position,
	memberName string,
	state *l.ProjectState,
) option.Option[symbols.Indexable] {
	if memberName == "" || strings.Contains(memberName, ".") {
		return option.None[symbols.Indexable]()
	}

	enum, ok := s.findExpectedEnumArgumentAtCursor(doc, cursorPosition, state)
	if !ok {
		return option.None[symbols.Indexable]()
	}

	for _, enumerator := range enum.GetEnumerators() {
		if enumerator.GetName() == memberName {
			return option.Some[symbols.Indexable](enumerator)
		}
	}

	return option.None[symbols.Indexable]()
}
