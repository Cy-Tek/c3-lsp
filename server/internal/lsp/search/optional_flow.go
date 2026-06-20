package search

import (
	"strings"

	"github.com/pherrymason/c3-lsp/internal/lsp/project_state"
	"github.com/pherrymason/c3-lsp/internal/lsp/search_params"
	"github.com/pherrymason/c3-lsp/pkg/document"
	"github.com/pherrymason/c3-lsp/pkg/option"
	"github.com/pherrymason/c3-lsp/pkg/symbols"
	sitter "github.com/smacker/go-tree-sitter"
)

// resolveOptionalFlowVariableType refines locals introduced by optional
// control-flow syntax.
//
// Parser extraction records `if (try value = optional)` aliases before the
// whole workspace is available, so the alias starts with a placeholder type.
// Search resolves the source expression at request time and removes the
// Optional marker to expose the value type inside the if body.
func (s Search) resolveOptionalFlowVariableType(variable *symbols.Variable, doc *document.Document, state *project_state.ProjectState, debugger FindDebugger) *symbols.Variable {
	if doc == nil {
		return variable
	}

	info := variable.GetOptionalFlowInfo()
	if info.IsNone() || info.Get().Kind != symbols.OptionalFlowTryAlias {
		return variable
	}

	sourceType := s.resolveOptionalFlowSourceType(info.Get(), doc, state, debugger)
	if sourceType.IsNone() {
		return variable
	}

	resolvedVariable := *variable
	resolvedVariable.Type = sourceType.Get().WithoutOptional()
	return &resolvedVariable
}

// resolveOptionalFlowSourceType resolves the expression that an optional-flow
// alias unwraps.
func (s Search) resolveOptionalFlowSourceType(info symbols.OptionalFlowInfo, doc *document.Document, state *project_state.ProjectState, debugger FindDebugger) option.Option[symbols.Type] {
	position := optionalFlowSourceLookupPosition(info)

	searchParams := search_params.BuildSearchBySymbolUnderCursor(
		doc,
		*state.GetUnitModulesByDoc(doc.URI),
		position,
	)
	result := s.findClosestSymbolDeclaration(searchParams, state, debugger.goIn())
	if result.IsNone() {
		return option.None[symbols.Type]()
	}

	return typeOfIndexable(result.Get())
}

// optionalFlowSourceLookupPosition returns a cursor position that resolves the
// semantic symbol represented by an optional-flow source expression.
//
// A plain source such as `value` should resolve at the identifier. A call source
// such as `read_byte()` should resolve at the callable name rather than the
// closing paren, because the callable return type is the value being unwrapped.
func optionalFlowSourceLookupPosition(info symbols.OptionalFlowInfo) symbols.Position {
	sourceText := strings.TrimSpace(info.SourceExpression)
	if parenIndex := strings.Index(sourceText, "("); parenIndex > 0 {
		prefix := strings.TrimSpace(sourceText[:parenIndex])
		if prefix != "" {
			position := info.SourceRange.Start
			position.Character += uint(len(prefix) - 1)
			return position
		}
	}

	position := info.SourceRange.End
	if position.Character > 0 {
		position = position.RewindCharacter()
	}
	return position
}

// refineOptionalVariableTypeAtPosition returns a request-local copy of variable
// when C3 optional flow proves it has a non-empty result at position.
func (s Search) refineOptionalVariableTypeAtPosition(variable *symbols.Variable, doc *document.Document, position symbols.Position) *symbols.Variable {
	if doc == nil || !variable.GetType().IsOptional() {
		return variable
	}

	tree := doc.ContextSyntaxTree
	if tree == nil {
		return variable
	}

	if !optionalVariableIsUnwrappedAtPosition(tree.RootNode(), []byte(doc.SourceCode.Text), variable.GetName(), position) {
		return variable
	}

	refinedVariable := *variable
	refinedVariable.Type = refinedVariable.Type.WithoutOptional()
	return &refinedVariable
}

// optionalVariableIsUnwrappedAtPosition reports whether C3 optional flow makes
// variableName non-optional at position.
func optionalVariableIsUnwrappedAtPosition(root *sitter.Node, sourceCode []byte, variableName string, position symbols.Position) bool {
	return optionalVariableIsUnwrappedInNode(root, sourceCode, variableName, position)
}

func optionalVariableIsUnwrappedInNode(node *sitter.Node, sourceCode []byte, variableName string, position symbols.Position) bool {
	if node == nil {
		return false
	}

	if node.Type() == "if_stmt" && ifStatementUnwrapsOptionalAtPosition(node, sourceCode, variableName, position) {
		return true
	}

	for i := 0; i < int(node.ChildCount()); i++ {
		if optionalVariableIsUnwrappedInNode(node.Child(i), sourceCode, variableName, position) {
			return true
		}
	}

	return false
}

// ifStatementUnwrapsOptionalAtPosition handles the C3 flow rules visible to
// symbol lookup: `if (try value)` unwraps inside the if body, `if (catch value)`
// unwraps inside its else body, and an escaping catch body unwraps after the if
// statement.
func ifStatementUnwrapsOptionalAtPosition(ifNode *sitter.Node, sourceCode []byte, variableName string, position symbols.Position) bool {
	body := ifStatementBodyNode(ifNode)
	if body == nil {
		return false
	}

	bodyRange := symbols.NewRangeFromTreeSitterPositions(body.StartPoint(), body.EndPoint())
	if bodyRange.HasPosition(position) && ifConditionTryUnwrapsVariable(ifNode, sourceCode, variableName) {
		return true
	}

	if elseBodyRange := ifElseBodyRange(ifNode); elseBodyRange.IsSome() && elseBodyRange.Get().HasPosition(position) && ifConditionCatchUnwrapsVariable(ifNode, sourceCode, variableName) {
		return true
	}

	if nodeEndsBeforePosition(ifNode, position) && ifConditionCatchUnwrapsVariable(ifNode, sourceCode, variableName) && optionalFlowBodyEscapes(body, sourceCode) {
		return true
	}

	return false
}

func ifElseBodyRange(ifNode *sitter.Node) option.Option[symbols.Range] {
	elsePart := firstDirectChildByType(ifNode, "else_part")
	if elsePart == nil {
		return option.None[symbols.Range]()
	}

	body := ifStatementBodyNode(elsePart)
	if body == nil {
		return option.None[symbols.Range]()
	}

	return option.Some(symbols.NewRangeFromTreeSitterPositions(body.StartPoint(), body.EndPoint()))
}

// ifStatementBodyNode returns either a braced body or the compact single
// statement body used by C3 forms such as `if (catch value) return false;`.
func ifStatementBodyNode(node *sitter.Node) *sitter.Node {
	if body := firstDirectChildByType(node, "compound_stmt"); body != nil {
		return body
	}

	for i := 0; i < int(node.ChildCount()); i++ {
		child := node.Child(i)
		switch child.Type() {
		case "return_stmt", "break_stmt", "continue_stmt", "expr_stmt", "if_stmt", "while_stmt", "for_stmt":
			return child
		}
	}

	return nil
}

func ifConditionTryUnwrapsVariable(ifNode *sitter.Node, sourceCode []byte, variableName string) bool {
	matches := false
	walkNodes(ifNode, func(node *sitter.Node) {
		if matches || node.Type() != "try_unwrap" || optionalFlowNodeHasAssignment(node) {
			return
		}

		sourceName := optionalFlowFirstIdentifier(node, sourceCode)
		matches = sourceName == variableName
	})

	return matches
}

func ifConditionCatchUnwrapsVariable(ifNode *sitter.Node, sourceCode []byte, variableName string) bool {
	matches := false
	walkNodes(ifNode, func(node *sitter.Node) {
		if matches || node.Type() != "catch_unwrap" {
			return
		}

		sourceNode := optionalFlowCatchSourceNode(node)
		sourceName := optionalFlowFirstIdentifier(sourceNode, sourceCode)
		matches = sourceName == variableName
	})

	return matches
}

func optionalFlowCatchSourceNode(catchNode *sitter.Node) *sitter.Node {
	if optionalFlowNodeHasAssignment(catchNode) {
		seenEquals := false
		for i := 0; i < int(catchNode.ChildCount()); i++ {
			child := catchNode.Child(i)
			if child.Type() == "=" {
				seenEquals = true
				continue
			}
			if seenEquals && child.IsNamed() {
				return child
			}
		}
	}

	return firstDirectChildByType(catchNode, "catch_unwrap_list")
}

func optionalFlowFirstIdentifier(node *sitter.Node, sourceCode []byte) string {
	if node == nil {
		return ""
	}

	if node.Type() == "ident" {
		return node.Content(sourceCode)
	}

	if node.Type() == "ident_expr" {
		if ident := firstDirectChildByType(node, "ident"); ident != nil {
			return ident.Content(sourceCode)
		}
	}

	for i := 0; i < int(node.ChildCount()); i++ {
		if name := optionalFlowFirstIdentifier(node.Child(i), sourceCode); name != "" {
			return name
		}
	}

	return ""
}

func optionalFlowNodeHasAssignment(node *sitter.Node) bool {
	for i := 0; i < int(node.ChildCount()); i++ {
		if node.Child(i).Type() == "=" {
			return true
		}
	}

	return false
}

func optionalFlowBodyEscapes(body *sitter.Node, sourceCode []byte) bool {
	escapes := false
	walkNodes(body, func(node *sitter.Node) {
		if escapes {
			return
		}

		switch node.Type() {
		case "return_stmt", "break_stmt", "continue_stmt":
			escapes = true
		case "expr_stmt":
			// Rethrow `!` is an expression-level escape in C3. The current CST does
			// not expose a stable named rethrow node, so keep this textual check local
			// to expression statements in the catch body.
			escapes = strings.Contains(node.Content(sourceCode), "!") || expressionStatementCallsUnreachable(node, sourceCode)
		}
	})

	return escapes
}

func expressionStatementCallsUnreachable(exprStmt *sitter.Node, sourceCode []byte) bool {
	callsUnreachable := false
	walkNodes(exprStmt, func(node *sitter.Node) {
		if callsUnreachable || node.Type() != "call_expr" {
			return
		}

		callName := optionalFlowFirstIdentifier(node, sourceCode)
		callsUnreachable = callName == "unreachable"
	})

	return callsUnreachable
}

func firstDirectChildByType(node *sitter.Node, nodeType string) *sitter.Node {
	for i := 0; i < int(node.ChildCount()); i++ {
		child := node.Child(i)
		if child.Type() == nodeType {
			return child
		}
	}

	return nil
}

func walkNodes(node *sitter.Node, visit func(*sitter.Node)) {
	if node == nil {
		return
	}

	visit(node)
	for i := 0; i < int(node.ChildCount()); i++ {
		walkNodes(node.Child(i), visit)
	}
}

func nodeEndsBeforePosition(node *sitter.Node, position symbols.Position) bool {
	end := symbols.NewPositionFromTreeSitterPoint(node.EndPoint())
	return end.Line < position.Line || (end.Line == position.Line && end.Character <= position.Character)
}
