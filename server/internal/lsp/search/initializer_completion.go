package search

import (
	"cmp"
	"slices"
	"strings"

	l "github.com/pherrymason/c3-lsp/internal/lsp/project_state"
	"github.com/pherrymason/c3-lsp/pkg/document"
	"github.com/pherrymason/c3-lsp/pkg/option"
	"github.com/pherrymason/c3-lsp/pkg/symbols"
	protocol "github.com/tliron/glsp/protocol_3_16"
)

// initializerDesignatorContext describes a completion request inside an
// aggregate initializer designator such as `{ .field = value }` or
// `{ .bit_flag }`. The prefix range covers only the identifier portion after
// the dot, because the dot is already part of the user's source text and should
// not be replaced when a completion item is accepted.
type initializerDesignatorContext struct {
	// openBraceOffset is the byte offset of the `{` that owns the
	// dot-designated initializer member.
	openBraceOffset int
	// prefix is the already-typed identifier text after the designator dot.
	prefix string
	// prefixRange covers only prefix so completion acceptance preserves the dot.
	prefixRange symbols.Range
}

// initializerTypeContext records the expected aggregate type for an initializer
// and the cursor position used when resolving that type through the existing
// module/import visibility rules.
type initializerTypeContext struct {
	// typeName is the aggregate type name inferred for the initializer.
	typeName string
	// typeModule is present when a parameter or type annotation already carries
	// a defining module, letting type resolution prefer that module first.
	typeModule option.Option[string]
	// position is the cursor position used for current-module/import visibility.
	position symbols.Position
}

// initializerCallable records a resolved call target plus whether the source
// syntax already supplies the method receiver before the call parentheses.
type initializerCallable struct {
	function            *symbols.Function
	hasImplicitReceiver bool
	receiverType        option.Option[symbols.Type]
}

// buildInitializerCompletionItems returns struct or bitstruct member
// completions when the cursor is inside a dot-designated `{ ... }` initializer
// and the initializer's target type can be inferred from the left-hand
// declaration or from the surrounding function-call argument. It deliberately
// returns nil when inference is ambiguous so normal completion behavior remains
// available as a fallback.
func (s *Search) buildInitializerCompletionItems(
	doc *document.Document,
	cursorPosition symbols.Position,
	state *l.ProjectState,
) ([]protocol.CompletionItem, bool) {
	designator, ok := detectInitializerDesignator(doc, cursorPosition)
	if !ok {
		return nil, false
	}

	typeContext, ok := s.inferInitializerType(doc, cursorPosition, designator.openBraceOffset, state)
	if !ok {
		return nil, false
	}

	aggregate, ok := s.findAggregateType(doc, typeContext, state)
	if !ok {
		return nil, false
	}

	items := aggregateInitializerItems(aggregate, designator)
	slices.SortFunc(items, func(a, b protocol.CompletionItem) int {
		return cmp.Compare(strings.ToLower(a.Label), strings.ToLower(b.Label))
	})

	return items, true
}

// findInitializerMemberDeclaration resolves a dot-designated initializer member
// under cursor to its struct or bitstruct member declaration. This gives
// go-to-definition and reference resolution the same type inference used by
// completion for constructs like `WindowFlags flags = { .borderless }` and
// `call({ .field })`.
func (s *Search) findInitializerMemberDeclaration(
	doc *document.Document,
	cursorPosition symbols.Position,
	state *l.ProjectState,
) option.Option[symbols.Indexable] {
	designator, ok := detectInitializerDesignator(doc, cursorPosition)
	if !ok {
		return option.None[symbols.Indexable]()
	}

	memberName := initializerDesignatorNameAtPosition(doc.SourceCode.Text, cursorPosition.IndexIn(doc.SourceCode.Text))
	if memberName == "" {
		return option.None[symbols.Indexable]()
	}

	typeContext, ok := s.inferInitializerType(doc, cursorPosition, designator.openBraceOffset, state)
	if !ok {
		return option.None[symbols.Indexable]()
	}

	aggregate, ok := s.findAggregateType(doc, typeContext, state)
	if !ok {
		return option.None[symbols.Indexable]()
	}

	for _, member := range aggregateMembers(aggregate) {
		if member.GetName() == memberName {
			return option.Some[symbols.Indexable](member)
		}
	}

	return option.None[symbols.Indexable]()
}

// detectInitializerDesignator recognizes completion after the dot or after a
// partially typed identifier in an initializer designator. It also identifies
// the nearest unmatched opening brace so later inference can inspect the
// expression that introduced the initializer.
func detectInitializerDesignator(doc *document.Document, cursorPosition symbols.Position) (initializerDesignatorContext, bool) {
	source := doc.SourceCode.Text
	cursorOffset := cursorPosition.IndexIn(source)
	if cursorOffset < 0 || cursorOffset > len(source) {
		return initializerDesignatorContext{}, false
	}

	prefixStart := cursorOffset
	for prefixStart > 0 && isIdentChar(source[prefixStart-1]) {
		prefixStart--
	}
	if prefixStart == 0 || source[prefixStart-1] != '.' {
		return initializerDesignatorContext{}, false
	}

	dotOffset := prefixStart - 1
	if !isInitializerDesignatorDot(source, dotOffset) {
		return initializerDesignatorContext{}, false
	}

	openBraceOffset, ok := unmatchedOpenBraceBefore(source, dotOffset)
	if !ok {
		return initializerDesignatorContext{}, false
	}

	return initializerDesignatorContext{
		openBraceOffset: openBraceOffset,
		prefix:          source[prefixStart:cursorOffset],
		prefixRange: symbols.Range{
			Start: doc.SourceCode.OffsetToPosition(prefixStart),
			End:   cursorPosition,
		},
	}, true
}

// initializerDesignatorNameAtPosition returns the complete identifier following
// a designator dot when cursorOffset is inside or at the end of that identifier.
// It returns an empty string when the cursor is not on an identifier segment.
func initializerDesignatorNameAtPosition(source string, cursorOffset int) string {
	if cursorOffset < 0 || cursorOffset > len(source) {
		return ""
	}

	start := cursorOffset
	for start > 0 && isIdentChar(source[start-1]) {
		start--
	}
	if start == 0 || source[start-1] != '.' {
		return ""
	}

	end := cursorOffset
	for end < len(source) && isIdentChar(source[end]) {
		end++
	}

	return source[start:end]
}

// isInitializerDesignatorDot performs a cheap local check before the more
// expensive unmatched-brace scan. Initializer designators start a field entry,
// so the previous significant byte before the dot must be `{` for the first
// field or `,` for a subsequent field; ordinary access paths like `value.`
// fail here without scanning the whole document prefix.
func isInitializerDesignatorDot(source string, dotOffset int) bool {
	i := skipSpaceBackward(source, dotOffset-1)
	if i < 0 {
		return false
	}

	return source[i] == '{' || source[i] == ','
}

// inferInitializerType checks the currently supported initializer contexts in
// priority order: a declaration or assignment immediately before `{`, then a
// function-call argument whose parameter type provides the expected aggregate
// type. More contexts can be added here without changing the completion path.
func (s *Search) inferInitializerType(
	doc *document.Document,
	cursorPosition symbols.Position,
	openBraceOffset int,
	state *l.ProjectState,
) (initializerTypeContext, bool) {
	// An explicit cast in front of the literal, `(Type) { .field }`, is the
	// strongest signal and is the only type source when the literal is passed to
	// an untyped macro parameter such as `entity.addComponent((Transform){...})`.
	if typeName, ok := inferInitializerTypeFromCast(doc.SourceCode.Text, openBraceOffset); ok {
		return initializerTypeContext{
			typeName:   typeName,
			typeModule: option.None[string](),
			position:   cursorPosition,
		}, true
	}

	if typeName, ok := inferInitializerTypeFromAssignment(doc.SourceCode.Text, openBraceOffset); ok {
		return initializerTypeContext{
			typeName:   typeName,
			typeModule: option.None[string](),
			position:   cursorPosition,
		}, true
	}

	if typeContext, ok := inferInitializerTypeFromReturn(doc, cursorPosition, openBraceOffset, state); ok {
		return typeContext, true
	}

	if typeContext, ok := s.inferInitializerTypeFromCallArgument(doc, cursorPosition, openBraceOffset, state); ok {
		return typeContext, true
	}

	return initializerTypeContext{}, false
}

// inferInitializerTypeFromCast extracts the target type of a compound literal
// that is preceded by an explicit C3 type cast, such as
// `(TransformComponent) { .position = ... }`. This is the canonical way to assert
// an aggregate literal's type when neither a declaration nor a typed parameter is
// available, e.g. the argument to an untyped macro parameter. A non-type inner
// expression is harmless: findAggregateType simply fails to resolve it and
// completion falls through to the other inference strategies.
func inferInitializerTypeFromCast(source string, openBraceOffset int) (string, bool) {
	closeParen := skipSpaceBackward(source, openBraceOffset-1)
	if closeParen < 0 || source[closeParen] != ')' {
		return "", false
	}

	depth := 0
	openParen := -1
	for i := closeParen; i >= 0; i-- {
		if source[i] == ')' {
			depth++
		} else if source[i] == '(' {
			depth--
			if depth == 0 {
				openParen = i
				break
			}
		}
	}
	if openParen < 0 {
		return "", false
	}

	inner := strings.TrimSpace(source[openParen+1 : closeParen])
	// A cast wraps a single type expression. A comma means an argument list, not a
	// cast, so this is not a `(Type){...}` literal.
	if inner == "" || strings.Contains(inner, ",") {
		return "", false
	}

	return firstTypeName(inner)
}

// inferInitializerTypeFromAssignment extracts the declared left-hand type from
// a declaration-style initializer such as `WindowFlags flags = { . }`. The
// returned value is the outer type name, preserving a module qualifier when one
// is present.
func inferInitializerTypeFromAssignment(source string, openBraceOffset int) (string, bool) {
	i := skipSpaceBackward(source, openBraceOffset-1)
	if i < 0 || source[i] != '=' || isComparisonOrFatArrow(source, i) {
		return "", false
	}

	statementStart := statementStartBefore(source, i)
	leftHandSide := strings.TrimSpace(source[statementStart:i])
	if leftHandSide == "" {
		return "", false
	}

	varNameStart, ok := trailingIdentifierStart(leftHandSide, len(leftHandSide)-1)
	if !ok {
		return "", false
	}

	typeExpr := strings.TrimSpace(leftHandSide[:varNameStart])
	return firstTypeName(typeExpr)
}

// inferInitializerTypeFromReturn uses the containing function's declared return
// type for a return initializer such as `return { .field = value }`.
func inferInitializerTypeFromReturn(
	doc *document.Document,
	cursorPosition symbols.Position,
	openBraceOffset int,
	state *l.ProjectState,
) (initializerTypeContext, bool) {
	if !initializerStartsReturnExpression(doc.SourceCode.Text, openBraceOffset) {
		return initializerTypeContext{}, false
	}

	unitModules := state.GetUnitModulesByDoc(doc.URI)
	if unitModules == nil {
		return initializerTypeContext{}, false
	}

	functionRange, hasFunctionRange := containingFunctionRange(doc, doc.URI, cursorPosition, state)
	for _, module := range unitModules.Modules() {
		for _, function := range module.ChildrenFunctions {
			if function.GetDocumentURI() != doc.URI {
				continue
			}
			if !function.GetDocumentRange().HasPosition(cursorPosition) &&
				(!hasFunctionRange || !functionRange.HasPosition(function.GetDocumentRange().Start)) {
				continue
			}

			returnType := function.GetReturnType()
			if returnType == nil || returnType.GetName() == "" {
				return initializerTypeContext{}, false
			}

			typeModule := option.None[string]()
			if returnType.GetModule() != "" {
				typeModule = option.Some(returnType.GetModule())
			}

			return initializerTypeContext{
				typeName:   returnType.GetName(),
				typeModule: typeModule,
				position:   cursorPosition,
			}, true
		}
	}

	if hasFunctionRange {
		if typeContext, ok := inferInitializerTypeFromFunctionLikeHeader(doc, cursorPosition, functionRange); ok {
			return typeContext, true
		}
	}

	return initializerTypeContext{}, false
}

// initializerStartsReturnExpression reports whether the initializer opening
// brace is the first token after a return keyword in the current statement.
func initializerStartsReturnExpression(source string, openBraceOffset int) bool {
	i := skipSpaceBackward(source, openBraceOffset-1)
	if i < 0 {
		return false
	}

	returnStart, ok := trailingIdentifierStart(source, i)
	if !ok || source[returnStart:i+1] != "return" {
		return false
	}

	beforeReturn := returnStart - 1
	if beforeReturn >= 0 && isIdentChar(source[beforeReturn]) {
		return false
	}

	statementStart := statementStartBefore(source, returnStart)
	return strings.TrimSpace(source[statementStart:returnStart]) == ""
}

// inferInitializerTypeFromFunctionLikeHeader recovers the declared return type
// from a textual function or macro header when transient body syntax prevented
// the parser from indexing the containing callable.
func inferInitializerTypeFromFunctionLikeHeader(doc *document.Document, cursorPosition symbols.Position, functionRange symbols.Range) (initializerTypeContext, bool) {
	source := doc.SourceCode.Text
	startOffset := functionRange.Start.IndexIn(source)
	endOffset := functionRange.End.IndexIn(source)
	if startOffset < 0 || endOffset < startOffset || startOffset >= len(source) {
		return initializerTypeContext{}, false
	}
	if endOffset > len(source) {
		endOffset = len(source)
	}

	braceRelative := strings.IndexByte(source[startOffset:endOffset], '{')
	if braceRelative < 0 {
		return initializerTypeContext{}, false
	}

	header := strings.TrimSpace(source[startOffset : startOffset+braceRelative])
	switch {
	case strings.HasPrefix(header, "fn "):
		header = strings.TrimSpace(strings.TrimPrefix(header, "fn "))
	case strings.HasPrefix(header, "macro "):
		header = strings.TrimSpace(strings.TrimPrefix(header, "macro "))
	default:
		return initializerTypeContext{}, false
	}

	parenIndex := strings.IndexByte(header, '(')
	if parenIndex < 0 {
		return initializerTypeContext{}, false
	}

	beforeParams := strings.TrimSpace(header[:parenIndex])
	nameStart, ok := trailingIdentifierStart(beforeParams, len(beforeParams)-1)
	if !ok {
		return initializerTypeContext{}, false
	}

	typeExpr := strings.TrimSpace(beforeParams[:nameStart])
	typeName, ok := firstTypeName(typeExpr)
	if !ok || typeName == "" {
		return initializerTypeContext{}, false
	}

	return initializerTypeContext{
		typeName:   typeName,
		typeModule: option.None[string](),
		position:   cursorPosition,
	}, true
}

// inferInitializerTypeFromCallArgument finds the enclosing function call and
// uses the argument index of the initializer to read the corresponding
// parameter type from the resolved function symbol.
func (s *Search) inferInitializerTypeFromCallArgument(
	doc *document.Document,
	cursorPosition symbols.Position,
	openBraceOffset int,
	state *l.ProjectState,
) (initializerTypeContext, bool) {
	source := doc.SourceCode.Text
	callParenOffset, ok := unmatchedOpenParenBefore(source, openBraceOffset)
	if !ok {
		return initializerTypeContext{}, false
	}

	callee := calleeBeforeParen(source, callParenOffset)
	if callee == "" {
		return initializerTypeContext{}, false
	}

	argumentIndex := argumentIndexBeforeInitializer(source, callParenOffset+1, openBraceOffset)
	callable, ok := s.findCallableForInitializer(doc, cursorPosition, callee, state)
	if !ok {
		return initializerTypeContext{}, false
	}
	if callable.hasImplicitReceiver {
		argumentIndex++
	}

	arguments := callable.function.GetArguments()
	if argumentIndex < 0 || argumentIndex >= len(arguments) {
		return initializerTypeContext{}, false
	}

	argumentType := arguments[argumentIndex].GetType()
	if argumentType == nil || argumentType.GetName() == "" {
		return initializerTypeContext{}, false
	}
	resolvedArgumentType := s.resolveInitializerArgumentType(*argumentType, callable)

	typeModule := option.None[string]()
	if resolvedArgumentType.GetModule() != "" {
		typeModule = option.Some(resolvedArgumentType.GetModule())
	}

	return initializerTypeContext{
		typeName:   resolvedArgumentType.GetName(),
		typeModule: typeModule,
		position:   cursorPosition,
	}, true
}

// resolveInitializerArgumentType substitutes a generic method parameter with
// the concrete generic argument supplied by the member-call receiver. For
// example, `List{Answers}.push(Type element)` should infer an initializer for
// `Answers`, not for the generic placeholder `Type`.
func (s *Search) resolveInitializerArgumentType(argumentType symbols.Type, callable initializerCallable) symbols.Type {
	if !argumentType.IsGenericArgument() || callable.receiverType.IsNone() {
		return argumentType
	}

	receiverType := callable.receiverType.Get()
	if !receiverType.HasGenericArguments() {
		return argumentType
	}

	return receiverType.GetGenericArgument(0).WithDerivedShapeFrom(argumentType)
}

// findCallableForInitializer resolves a function or method name as it is typed
// before an initializer-containing call. Explicit module paths are resolved
// through the same scoped symbol lookup used by normal completion.
func (s *Search) findCallableForInitializer(
	doc *document.Document,
	cursorPosition symbols.Position,
	callee string,
	state *l.ProjectState,
) (initializerCallable, bool) {
	if callable, ok := s.findMemberCallableForInitializer(doc, cursorPosition, callee, state); ok {
		return callable, true
	}

	scopedModulePath := option.None[symbols.ModulePath]()
	calleeName := callee
	if strings.Contains(callee, "::") {
		lastSep := strings.LastIndex(callee, "::")
		scopedModulePath = option.Some(symbols.NewModulePathFromString(callee[:lastSep]))
		calleeName = callee[lastSep+2:]
	}

	scopeSymbols := s.findSymbolsInScope(FindSymbolsParams{
		docId:              doc.URI,
		scopedToModulePath: scopedModulePath,
		position:           option.Some(cursorPosition),
	}, state)

	for _, candidate := range scopeSymbols {
		function, ok := candidate.(*symbols.Function)
		if !ok {
			continue
		}

		if function.GetName() == calleeName || function.GetMethodName() == calleeName || function.GetFullName() == calleeName {
			return initializerCallable{function: function}, true
		}
	}

	return initializerCallable{}, false
}

// findMemberCallableForInitializer resolves call syntax like
// `value.method({ .field })`. The receiver expression before the final dot is
// already supplied by member-call syntax, so the first initializer argument maps
// to the method parameter after `self`.
func (s *Search) findMemberCallableForInitializer(
	doc *document.Document,
	cursorPosition symbols.Position,
	callee string,
	state *l.ProjectState,
) (initializerCallable, bool) {
	receiverExpr, methodName, ok := splitMemberCallCallee(callee)
	if !ok {
		return initializerCallable{}, false
	}

	receiverName := receiverExpr
	if lastDot := strings.LastIndex(receiverName, "."); lastDot >= 0 {
		receiverName = receiverName[lastDot+1:]
	}
	receiverType := lexicalReceiverTypeForBareAccess(doc, cursorPosition, receiverName)
	if receiverType.IsNone() {
		return initializerCallable{}, false
	}
	semanticReceiverType := lexicalReceiverSemanticTypeForBareAccess(doc, cursorPosition, receiverName)

	scopeSymbols := s.findSymbolsInScope(FindSymbolsParams{
		docId:                  doc.URI,
		scopedToModulePath:     option.None[symbols.ModulePath](),
		position:               option.Some(cursorPosition),
		includeReceiverMethods: true,
	}, state)

	for _, candidate := range scopeSymbols {
		function, ok := candidate.(*symbols.Function)
		if !ok || function.GetMethodName() != methodName {
			continue
		}
		if initializerMethodReceiverMatches(function, receiverType.Get()) {
			return initializerCallable{
				function:            function,
				hasImplicitReceiver: true,
				receiverType:        semanticReceiverType,
			}, true
		}
	}

	return initializerCallable{}, false
}

// splitMemberCallCallee separates `receiver.method` without treating
// module-qualified function calls such as `sdl3::create_window` as member calls.
func splitMemberCallCallee(callee string) (string, string, bool) {
	lastDot := strings.LastIndex(callee, ".")
	if lastDot <= 0 || lastDot == len(callee)-1 {
		return "", "", false
	}

	return callee[:lastDot], callee[lastDot+1:], true
}

// initializerMethodReceiverMatches compares the textual receiver type recovered
// from source against a method's parsed receiver identifier. Both may be module
// qualified, so leaf-name matches are accepted after exact matches.
func initializerMethodReceiverMatches(function *symbols.Function, receiverType string) bool {
	methodReceiver := strings.TrimRight(function.GetTypeIdentifier(), "*?")
	receiverType = strings.TrimRight(receiverType, "*?")
	if methodReceiver == "" || receiverType == "" {
		return false
	}
	if methodReceiver == receiverType {
		return true
	}

	return leafIdentifier(methodReceiver) == leafIdentifier(receiverType)
}

// leafIdentifier removes a module qualifier from a type or symbol name so
// receiver matching can compare imported and unqualified spellings.
func leafIdentifier(typeName string) string {
	if lastSep := strings.LastIndex(typeName, "::"); lastSep >= 0 {
		return typeName[lastSep+2:]
	}

	return typeName
}

// findAggregateType resolves an expected initializer type to the corresponding
// struct or bitstruct symbol. The lookup first honors the type's own module
// metadata, then falls back to scope-aware symbol lookup so imported modules and
// current-module declarations behave like other completion contexts.
func (s *Search) findAggregateType(
	doc *document.Document,
	typeContext initializerTypeContext,
	state *l.ProjectState,
) (symbols.Indexable, bool) {
	typeName := typeContext.typeName
	scopedModulePath := option.None[symbols.ModulePath]()

	if strings.Contains(typeName, "::") {
		lastSep := strings.LastIndex(typeName, "::")
		scopedModulePath = option.Some(symbols.NewModulePathFromString(typeName[:lastSep]))
		typeName = typeName[lastSep+2:]
	} else if typeContext.typeModule.IsSome() {
		moduleName := typeContext.typeModule.Get()
		if moduleName != "" {
			for _, candidate := range state.SearchByFQN(moduleName + "::" + typeName) {
				if isInitializerAggregate(candidate) {
					return candidate, true
				}
			}
			scopedModulePath = option.Some(symbols.NewModulePathFromString(moduleName))
		}
	}

	scopeSymbols := s.findSymbolsInScope(FindSymbolsParams{
		docId:              doc.URI,
		scopedToModulePath: scopedModulePath,
		position:           option.Some(typeContext.position),
	}, state)

	for _, candidate := range scopeSymbols {
		if candidate.GetName() == typeName && isInitializerAggregate(candidate) {
			return candidate, true
		}
	}

	return nil, false
}

// aggregateInitializerItems converts struct-like members into completion items
// with text edits that replace only the partial identifier after the existing
// designator dot.
func aggregateInitializerItems(aggregate symbols.Indexable, designator initializerDesignatorContext) []protocol.CompletionItem {
	members := aggregateMembers(aggregate)
	items := make([]protocol.CompletionItem, 0, len(members))
	for _, member := range members {
		if designator.prefix != "" && !strings.HasPrefix(member.GetName(), designator.prefix) {
			continue
		}

		item := completionItemForIndexable(member)
		item.TextEdit = protocol.TextEdit{
			NewText: member.GetName(),
			Range:   designator.prefixRange.ToLSP(),
		}
		items = append(items, item)
	}

	return items
}

// aggregateMembers returns the field-like children that can appear in a
// dot-designated initializer for supported aggregate symbols.
func aggregateMembers(aggregate symbols.Indexable) []*symbols.StructMember {
	switch typed := aggregate.(type) {
	case *symbols.Struct:
		return typed.GetMembers()
	case *symbols.Bitstruct:
		return typed.Members()
	default:
		return nil
	}
}

// isInitializerAggregate returns true for types whose named members are valid
// candidates in a dot-designated aggregate initializer.
func isInitializerAggregate(symbol symbols.Indexable) bool {
	switch symbol.(type) {
	case *symbols.Struct, *symbols.Bitstruct:
		return true
	default:
		return false
	}
}

// unmatchedOpenBraceBefore returns the nearest unmatched `{` that is still open
// at offset. Comments and string-like literals are skipped so brace characters
// in text do not confuse initializer detection.
func unmatchedOpenBraceBefore(source string, offset int) (int, bool) {
	stack := balancedDelimiterStackBefore(source, offset, '{', '}')
	if len(stack) == 0 {
		return 0, false
	}

	return stack[len(stack)-1], true
}

// unmatchedOpenParenBefore returns the nearest unmatched `(` that is still open
// at offset. It is used to discover the call enclosing an initializer argument.
func unmatchedOpenParenBefore(source string, offset int) (int, bool) {
	stack := balancedDelimiterStackBefore(source, offset, '(', ')')
	if len(stack) == 0 {
		return 0, false
	}

	return stack[len(stack)-1], true
}

// balancedDelimiterStackBefore tracks delimiter nesting up to offset while
// skipping comments and string/character literals. It intentionally keeps only
// delimiter offsets for one delimiter pair so callers can ask for braces or
// parentheses independently.
func balancedDelimiterStackBefore(source string, offset int, open byte, close byte) []int {
	stack := []int{}
	for i := 0; i < offset && i < len(source); i++ {
		next, skipped := skipLiteralOrComment(source, i)
		if skipped {
			i = next - 1
			continue
		}

		switch source[i] {
		case open:
			stack = append(stack, i)
		case close:
			if len(stack) > 0 {
				stack = stack[:len(stack)-1]
			}
		}
	}

	return stack
}

// argumentIndexBeforeInitializer counts top-level commas between the call's
// opening parenthesis and the initializer. Nested delimiters and literal text
// are skipped so commas inside strings, calls, collections, or nested
// initializers do not advance the argument index.
func argumentIndexBeforeInitializer(source string, startOffset int, initializerOffset int) int {
	argumentIndex := 0
	parenDepth := 0
	braceDepth := 0
	bracketDepth := 0

	for i := startOffset; i < initializerOffset && i < len(source); i++ {
		next, skipped := skipLiteralOrComment(source, i)
		if skipped {
			i = next - 1
			continue
		}

		switch source[i] {
		case '(':
			parenDepth++
		case ')':
			if parenDepth > 0 {
				parenDepth--
			}
		case '{':
			braceDepth++
		case '}':
			if braceDepth > 0 {
				braceDepth--
			}
		case '[':
			bracketDepth++
		case ']':
			if bracketDepth > 0 {
				bracketDepth--
			}
		case ',':
			if parenDepth == 0 && braceDepth == 0 && bracketDepth == 0 {
				argumentIndex++
			}
		}
	}

	return argumentIndex
}

// skipLiteralOrComment returns the byte offset immediately after a comment or
// string-like literal starting at offset. The boolean return is false when the
// current byte is ordinary source text.
func skipLiteralOrComment(source string, offset int) (int, bool) {
	if offset+1 < len(source) {
		switch source[offset : offset+2] {
		case "//":
			if newline := strings.IndexByte(source[offset+2:], '\n'); newline >= 0 {
				return offset + 2 + newline + 1, true
			}
			return len(source), true
		case "/*":
			if end := strings.Index(source[offset+2:], "*/"); end >= 0 {
				return offset + 2 + end + 2, true
			}
			return len(source), true
		case "<*":
			if end := strings.Index(source[offset+2:], "*>"); end >= 0 {
				return offset + 2 + end + 2, true
			}
			return len(source), true
		}
	}

	if source[offset] == '"' || source[offset] == '\'' {
		return quotedLiteralEnd(source, offset), true
	}

	return offset, false
}

// quotedLiteralEnd scans through a single- or double-quoted literal, honoring
// backslash escapes so an escaped quote does not end the literal early.
func quotedLiteralEnd(source string, startOffset int) int {
	quote := source[startOffset]
	for i := startOffset + 1; i < len(source); i++ {
		if source[i] == '\\' {
			i++
			continue
		}
		if source[i] == quote {
			return i + 1
		}
	}

	return len(source)
}

// skipSpaceBackward returns the first non-whitespace byte at or before offset.
func skipSpaceBackward(source string, offset int) int {
	for i := offset; i >= 0 && i < len(source); i-- {
		if !isSpace(source[i]) {
			return i
		}
	}

	return -1
}

// isComparisonOrFatArrow rejects common non-assignment operators that also end
// with `=` so initializer inference does not treat comparisons as declarations.
func isComparisonOrFatArrow(source string, equalsOffset int) bool {
	if equalsOffset <= 0 {
		return false
	}

	switch source[equalsOffset-1] {
	case '=', '!', '<', '>', '-':
		return true
	default:
		return false
	}
}

// statementStartBefore finds a conservative boundary for the declaration-like
// text that appears before an assignment. It stops at statement and block
// delimiters, which keeps the type extraction local to the current initializer.
func statementStartBefore(source string, offset int) int {
	for i := offset - 1; i >= 0; i-- {
		switch source[i] {
		case ';', '{', '}', '\n':
			return i + 1
		}
	}

	return 0
}

// trailingIdentifierStart returns the start offset of the last identifier in a
// string. This is used to separate a variable name from the type expression that
// precedes it in declaration-style initializers.
func trailingIdentifierStart(text string, offset int) (int, bool) {
	end := skipSpaceBackward(text, offset)
	if end < 0 || !isIdentChar(text[end]) {
		return 0, false
	}

	start := end
	for start > 0 && isIdentChar(text[start-1]) {
		start--
	}

	return start, true
}

// firstTypeName extracts the outer type name from a C3 type expression. It
// preserves module-path separators and intentionally stops before generic,
// pointer, optional, or collection suffixes.
func firstTypeName(typeExpr string) (string, bool) {
	for i := 0; i < len(typeExpr); i++ {
		if !isIdentChar(typeExpr[i]) {
			continue
		}

		start := i
		for i < len(typeExpr) && (isIdentChar(typeExpr[i]) || typeExpr[i] == ':') {
			i++
		}

		typeName := strings.Trim(typeExpr[start:i], ":")
		if isTypeQualifierToken(typeName) {
			continue
		}

		return typeName, typeName != ""
	}

	return "", false
}

// isTypeQualifierToken reports declaration modifiers that can precede the
// actual aggregate type in declaration-style initializer inference.
func isTypeQualifierToken(token string) bool {
	switch token {
	case "const", "volatile", "inline", "static", "tlocal":
		return true
	default:
		return false
	}
}

// calleeBeforeParen extracts the call target immediately before an opening
// parenthesis. Module paths are preserved so `sdl3::create_window(...)` can be
// resolved against imports.
func calleeBeforeParen(source string, parenOffset int) string {
	i := skipSpaceBackward(source, parenOffset-1)
	if i < 0 {
		return ""
	}

	end := i + 1
	for i >= 0 && (isIdentChar(source[i]) || source[i] == ':' || source[i] == '.') {
		i--
	}

	return strings.Trim(source[i+1:end], ".:")
}

// isSpace reports ASCII whitespace used in the source scanning helpers.
func isSpace(ch byte) bool {
	switch ch {
	case ' ', '\t', '\n', '\r':
		return true
	default:
		return false
	}
}
