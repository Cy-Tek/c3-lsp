package search

import (
	"strings"

	"github.com/pherrymason/c3-lsp/internal/lsp/project_state"
	"github.com/pherrymason/c3-lsp/pkg/option"
	"github.com/pherrymason/c3-lsp/pkg/symbols"
)

const macroReturnInferenceMaxDepth = 8

// inferUntypedMacroReturnType recovers the effective return type of an untyped
// C3 macro from a deliberately small set of return-expression shapes.
//
// C3C can execute compile-time macro bodies and infer their result type. The LSP
// cannot safely run that evaluator during lookup, but it can preserve useful
// editor behavior for common wrapper macros by recognizing simple cast returns
// and simple macro-call forwarding. Ambiguous bodies return None so ordinary
// lookup keeps its historical "unknown macro return" behavior.
func (s *Search) inferUntypedMacroReturnType(
	function *symbols.Function,
	state *project_state.ProjectState,
) option.Option[symbols.Type] {
	if function == nil || function.FunctionType() != symbols.Macro || function.GetReturnType().GetName() != "" {
		return option.None[symbols.Type]()
	}

	return s.inferMacroReturnType(function, state, map[string]string{}, map[string]bool{}, 0)
}

// inferMacroReturnType returns a macro's effective return type, using explicit
// return types when present and bounded body inference for untyped macros.
//
// substitutions maps compile-time parameter names such as `$Type` to the source
// text supplied by a forwarding call. Keeping this symbolic is intentional: for
// completions on `Pool{$Type}` the outer receiver type is enough, and the LSP
// does not need to evaluate `$Typefrom(...)` to a concrete component type.
func (s *Search) inferMacroReturnType(
	function *symbols.Function,
	state *project_state.ProjectState,
	substitutions map[string]string,
	visited map[string]bool,
	depth int,
) option.Option[symbols.Type] {
	if function == nil || function.FunctionType() != symbols.Macro {
		return option.None[symbols.Type]()
	}
	if depth > macroReturnInferenceMaxDepth {
		return option.None[symbols.Type]()
	}

	if returnType := function.GetReturnType(); returnType != nil && returnType.GetName() != "" {
		return macroReturnTypeWithSubstitutions(*returnType, substitutions, function.GetModuleString())
	}

	key := function.GetFQN()
	if visited[key] {
		return option.None[symbols.Type]()
	}
	visited[key] = true
	defer delete(visited, key)

	body := macroBodySource(function, state)
	if body.IsNone() {
		return option.None[symbols.Type]()
	}

	returnExpressions := macroReturnExpressions(body.Get())
	if len(returnExpressions) != 1 {
		return option.None[symbols.Type]()
	}

	expression := applyMacroReturnSubstitutions(returnExpressions[0], substitutions)
	if castType := inferCastReturnType(expression, function.GetModuleString()); castType.IsSome() {
		return castType
	}

	call := parseMacroReturnCall(expression)
	if call.IsNone() {
		return option.None[symbols.Type]()
	}

	callee := s.findMacroReturnCallee(function, call.Get(), state)
	if callee.IsNone() {
		return option.None[symbols.Type]()
	}

	calleeSubstitutions := macroCallSubstitutions(callee.Get(), call.Get().arguments)
	return s.inferMacroReturnType(callee.Get(), state, calleeSubstitutions, visited, depth+1)
}

// macroBodySource slices the macro body from the indexed declaration range.
//
// The symbol index stores source ranges but not parsed macro bodies. A textual
// slice is sufficient for the bounded inference supported here because all
// accepted return forms are single expressions in the declaration itself.
func macroBodySource(function *symbols.Function, state *project_state.ProjectState) option.Option[string] {
	doc := state.GetDocument(function.GetDocumentURI())
	if doc == nil {
		return option.None[string]()
	}

	source := doc.SourceCode.Text
	start := function.GetDocumentRange().Start.IndexIn(source)
	end := function.GetDocumentRange().End.IndexIn(source)
	if start < 0 || start >= len(source) || end <= start {
		return option.None[string]()
	}
	if end > len(source) {
		end = len(source)
	}

	declaration := source[start:end]
	open := strings.IndexByte(declaration, '{')
	close := strings.LastIndexByte(declaration, '}')
	if open < 0 || close <= open {
		return option.None[string]()
	}

	return option.Some(declaration[open+1 : close])
}

// macroReturnExpressions extracts top-level return expression text from a macro
// body without attempting to parse arbitrary C3.
//
// Semicolons inside parentheses, brackets, or generic braces are ignored so
// casts such as `(Pool{$Type}*)self.inner_pool` are treated as one expression.
func macroReturnExpressions(body string) []string {
	expressions := []string{}
	for i := 0; i < len(body); i++ {
		if !strings.HasPrefix(body[i:], "return") {
			continue
		}
		before := byte(' ')
		if i > 0 {
			before = body[i-1]
		}
		afterIndex := i + len("return")
		after := byte(' ')
		if afterIndex < len(body) {
			after = body[afterIndex]
		}
		if isIdentChar(before) || isIdentChar(after) {
			continue
		}

		expressionStart := afterIndex
		for expressionStart < len(body) && isSpace(body[expressionStart]) {
			expressionStart++
		}

		parenDepth := 0
		braceDepth := 0
		bracketDepth := 0
	returnEnd:
		for j := expressionStart; j < len(body); j++ {
			switch body[j] {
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
			case ';':
				if parenDepth == 0 && braceDepth == 0 && bracketDepth == 0 {
					expressions = append(expressions, strings.TrimSpace(body[expressionStart:j]))
					i = j
					break returnEnd
				}
			}
		}
	}

	return expressions
}

// inferCastReturnType recognizes C-style cast return expressions and converts
// the cast type expression into the local symbols.Type representation.
func inferCastReturnType(expression string, module string) option.Option[symbols.Type] {
	expression = strings.TrimSpace(expression)
	if !strings.HasPrefix(expression, "(") {
		return option.None[symbols.Type]()
	}

	close := matchingCloseParen(expression, 0)
	if close <= 1 {
		return option.None[symbols.Type]()
	}

	afterCast := strings.TrimSpace(expression[close+1:])
	if afterCast == "" || startsWithNonCastExpressionOperator(afterCast) {
		return option.None[symbols.Type]()
	}

	typeExpr := strings.TrimSpace(expression[1:close])
	if !looksLikeTypeExpression(typeExpr) {
		return option.None[symbols.Type]()
	}

	return macroReturnTypeFromExpression(typeExpr, module)
}

// macroReturnTypeFromExpression parses the type-expression subset shared with
// lexical receiver recovery, filling in the containing module for unqualified
// non-language types.
func macroReturnTypeFromExpression(typeExpr string, module string) option.Option[symbols.Type] {
	result := lexicalTypeFromExpression(typeExpr)
	if result.IsNone() {
		return result
	}

	parsedType := result.Get()
	if parsedType.GetModule() == "" && !parsedType.IsBaseTypeLanguage() {
		parsedType.SetModule(module)
	}

	return option.Some(parsedType)
}

// macroReturnTypeWithSubstitutions applies symbolic parameter substitutions to
// an already-indexed return type.
func macroReturnTypeWithSubstitutions(returnType symbols.Type, substitutions map[string]string, module string) option.Option[symbols.Type] {
	if len(substitutions) == 0 {
		return option.Some(returnType)
	}

	return macroReturnTypeFromExpression(applyMacroReturnSubstitutions(returnType.String(), substitutions), module)
}

// matchingCloseParen returns the matching close parenthesis for openIndex.
func matchingCloseParen(text string, openIndex int) int {
	depth := 0
	for i := openIndex; i < len(text); i++ {
		switch text[i] {
		case '(':
			depth++
		case ')':
			depth--
			if depth == 0 {
				return i
			}
		}
	}

	return -1
}

// startsWithNonCastExpressionOperator rejects parenthesized runtime expressions
// such as `(foo) + bar` that are not C-style casts.
func startsWithNonCastExpressionOperator(text string) bool {
	if text == "" {
		return true
	}
	switch text[0] {
	case '+', '-', '/', '%', '|', '!', '=', '<', '>', ',', ';', ':':
		return true
	default:
		return false
	}
}

// looksLikeTypeExpression keeps cast inference narrow by accepting only the
// punctuation used in C3 type expressions.
func looksLikeTypeExpression(typeExpr string) bool {
	if _, ok := firstTypeName(typeExpr); !ok {
		return false
	}

	for i := 0; i < len(typeExpr); i++ {
		ch := typeExpr[i]
		if isIdentChar(ch) || isSpace(ch) {
			continue
		}
		switch ch {
		case ':', '{', '}', ',', '*', '?', '[', ']':
			continue
		default:
			return false
		}
	}

	return true
}

type macroReturnCall struct {
	callee    string
	arguments []string
}

// parseMacroReturnCall recognizes a return expression that is exactly a direct
// or member call, such as `make()` or `descriptor.get_pool($Type)`.
func parseMacroReturnCall(expression string) option.Option[macroReturnCall] {
	expression = strings.TrimSpace(expression)
	open := topLevelCallOpen(expression)
	if open <= 0 {
		return option.None[macroReturnCall]()
	}

	close := matchingCloseParen(expression, open)
	if close < 0 || strings.TrimSpace(expression[close+1:]) != "" {
		return option.None[macroReturnCall]()
	}

	callee := strings.TrimSpace(expression[:open])
	if callee == "" || !callCalleeLooksSimple(callee) {
		return option.None[macroReturnCall]()
	}

	return option.Some(macroReturnCall{
		callee:    callee,
		arguments: splitTopLevelArguments(expression[open+1 : close]),
	})
}

// topLevelCallOpen finds the opening parenthesis for a simple top-level call.
func topLevelCallOpen(expression string) int {
	braceDepth := 0
	bracketDepth := 0
	for i := 0; i < len(expression); i++ {
		switch expression[i] {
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
		case '(':
			if braceDepth == 0 && bracketDepth == 0 {
				return i
			}
		}
	}

	return -1
}

// callCalleeLooksSimple restricts forwarding inference to ordinary identifiers,
// module-qualified names, or one member access.
func callCalleeLooksSimple(callee string) bool {
	for i := 0; i < len(callee); i++ {
		ch := callee[i]
		if isIdentChar(ch) {
			continue
		}
		switch ch {
		case '.', ':':
			continue
		default:
			return false
		}
	}

	return true
}

// splitTopLevelArguments splits call arguments while preserving nested generic
// and call syntax inside individual argument expressions.
func splitTopLevelArguments(arguments string) []string {
	arguments = strings.TrimSpace(arguments)
	if arguments == "" {
		return nil
	}

	var parts []string
	start := 0
	parenDepth := 0
	braceDepth := 0
	bracketDepth := 0
	for i := 0; i < len(arguments); i++ {
		switch arguments[i] {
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
				parts = append(parts, strings.TrimSpace(arguments[start:i]))
				start = i + 1
			}
		}
	}

	parts = append(parts, strings.TrimSpace(arguments[start:]))
	return parts
}

// findMacroReturnCallee resolves the direct or member macro call found in a
// return expression against the caller's module and local variable types.
func (s *Search) findMacroReturnCallee(
	caller *symbols.Function,
	call macroReturnCall,
	state *project_state.ProjectState,
) option.Option[*symbols.Function] {
	if strings.Contains(call.callee, ".") {
		receiverExpr, methodName, ok := splitMemberCallCallee(call.callee)
		if !ok {
			return option.None[*symbols.Function]()
		}

		receiverType := macroReturnReceiverType(caller, receiverExpr)
		if receiverType.IsNone() {
			return option.None[*symbols.Function]()
		}

		parentType := s.macroReturnTypeDeclaration(receiverType.Get(), caller.GetModuleString(), state)
		for _, receiver := range macroReturnReceiverQueryNames(receiverType.Get(), parentType) {
			for _, candidate := range state.SearchReceiverMethods(receiver, methodName) {
				if candidate.FunctionType() != symbols.Macro || candidate.GetMethodName() != methodName {
					continue
				}
				if parentType.IsSome() && !methodReceiverMatchesType(candidate, parentType.Get()) {
					continue
				}
				return option.Some(candidate)
			}
		}

		return option.None[*symbols.Function]()
	}

	for _, candidate := range state.SearchByFQN(macroReturnDirectCalleeFQN(call.callee, caller.GetModuleString())) {
		function, ok := candidate.(*symbols.Function)
		if ok && function.FunctionType() == symbols.Macro && function.GetMethodName() == call.callee {
			return option.Some(function)
		}
	}

	return option.None[*symbols.Function]()
}

// macroReturnReceiverType resolves the simple receiver expression before a
// member macro call inside caller's return expression.
func macroReturnReceiverType(caller *symbols.Function, receiverExpr string) option.Option[symbols.Type] {
	receiverName := receiverExpr
	if lastDot := strings.LastIndex(receiverName, "."); lastDot >= 0 {
		receiverName = receiverName[lastDot+1:]
	}
	receiverName = strings.TrimSpace(receiverName)
	if receiverName == "" {
		return option.None[symbols.Type]()
	}

	if receiverName == "self" && caller.GetTypeIdentifier() != "" {
		return option.Some(symbols.NewTypeFromString(caller.GetTypeIdentifier()+"*", caller.GetModuleString()))
	}

	if variable := caller.Variables[receiverName]; variable != nil && variable.GetType().GetName() != "" {
		return option.Some(*variable.GetType())
	}

	return option.None[symbols.Type]()
}

// macroReturnTypeDeclaration resolves a type to its indexed declaration for
// receiver-method relationship checks.
func (s *Search) macroReturnTypeDeclaration(
	valueType symbols.Type,
	defaultModule string,
	state *project_state.ProjectState,
) option.Option[symbols.Indexable] {
	query := valueType.GetFullQualifiedName()
	if valueType.GetModule() == "" && defaultModule != "" {
		query = defaultModule + "::" + valueType.GetName()
	}

	for _, candidate := range state.SearchByFQN(query) {
		return option.Some(candidate)
	}

	return option.None[symbols.Indexable]()
}

// macroReturnReceiverQueryNames builds receiver-method index keys from a
// textual type and, when available, its resolved declaration.
func macroReturnReceiverQueryNames(valueType symbols.Type, parentType option.Option[symbols.Indexable]) []string {
	names := []string{valueType.GetName()}
	if parentType.IsSome() {
		for _, name := range methodReceiverQueryNames(parentType.Get()) {
			if !stringSliceContains(names, name) {
				names = append(names, name)
			}
		}
	}

	return names
}

// macroReturnDirectCalleeFQN returns the FQN used for same-module direct macro
// call forwarding.
func macroReturnDirectCalleeFQN(callee string, module string) string {
	if strings.Contains(callee, "::") {
		return callee
	}

	return module + "::" + callee
}

// macroCallSubstitutions maps compile-time callee parameters to argument source
// text from a forwarding macro call.
func macroCallSubstitutions(callee *symbols.Function, arguments []string) map[string]string {
	substitutions := map[string]string{}
	argumentIds := callee.ArgumentIds()
	parameterOffset := 0
	// A method/macro's first parameter is its receiver and is not part of the
	// forwarded compile-time arguments. The receiver may be named anything, not
	// just `self`, so skip it whenever the callee is a method.
	if callee.GetTypeIdentifier() != "" && len(argumentIds) > 0 {
		parameterOffset = 1
	}

	for i, argument := range arguments {
		parameterIndex := parameterOffset + i
		if parameterIndex >= len(argumentIds) {
			break
		}

		name := argumentIds[parameterIndex]
		if name == "" {
			continue
		}
		substitutions[name] = strings.TrimSpace(argument)
	}

	return substitutions
}

// applyMacroReturnSubstitutions replaces exact identifier tokens according to
// substitutions.
func applyMacroReturnSubstitutions(text string, substitutions map[string]string) string {
	if len(substitutions) == 0 || text == "" {
		return text
	}

	var builder strings.Builder
	for i := 0; i < len(text); {
		if !isIdentChar(text[i]) {
			builder.WriteByte(text[i])
			i++
			continue
		}

		start := i
		for i < len(text) && isIdentChar(text[i]) {
			i++
		}
		token := text[start:i]
		if replacement, ok := substitutions[token]; ok {
			builder.WriteString(replacement)
		} else {
			builder.WriteString(token)
		}
	}

	return builder.String()
}

// stringSliceContains reports whether values already contains target.
func stringSliceContains(values []string, target string) bool {
	for _, value := range values {
		if value == target {
			return true
		}
	}

	return false
}
