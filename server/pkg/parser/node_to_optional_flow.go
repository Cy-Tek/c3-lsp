package parser

import (
	"strings"

	idx "github.com/pherrymason/c3-lsp/pkg/symbols"
	sitter "github.com/smacker/go-tree-sitter"
)

// findOptionalFlowVariables walks node and returns locals introduced by C3
// optional control-flow conditions.
//
// `try` and `catch` conditions can bind a scoped name without using a
// declaration statement, for example `if (try value = optional)` and
// `if (catch excuse = optional)`. The parser records those names as function
// locals with a document range limited to the `if` body so normal scope lookup
// can find them only where C3 makes them valid.
func (p *Parser) findOptionalFlowVariables(node *sitter.Node, currentModule *idx.Module, docId *string, sourceCode []byte) []*idx.Variable {
	var variables []*idx.Variable
	p.collectOptionalFlowVariables(node, currentModule, docId, sourceCode, &variables)

	return variables
}

// collectOptionalFlowVariables is an accumulator-style DFS used by
// findOptionalFlowVariables.
func (p *Parser) collectOptionalFlowVariables(node *sitter.Node, currentModule *idx.Module, docId *string, sourceCode []byte, variables *[]*idx.Variable) {
	if node == nil {
		return
	}

	switch node.Type() {
	case "try_unwrap":
		if variable := p.nodeToTryAliasVariable(node, currentModule, docId, sourceCode); variable != nil {
			*variables = append(*variables, variable)
		}
	case "catch_unwrap":
		if variable := p.nodeToCatchAliasVariable(node, currentModule, docId, sourceCode); variable != nil {
			*variables = append(*variables, variable)
		}
	}

	for i := 0; i < int(node.ChildCount()); i++ {
		p.collectOptionalFlowVariables(node.Child(i), currentModule, docId, sourceCode, variables)
	}
}

// nodeToTryAliasVariable converts `try value = optional` into a scoped local.
//
// The source expression is preserved so Search can resolve and unwrap the
// optional's semantic type once project-wide symbols are available.
func (p *Parser) nodeToTryAliasVariable(tryNode *sitter.Node, currentModule *idx.Module, docId *string, sourceCode []byte) *idx.Variable {
	aliasNode, sourceNode := optionalFlowAliasAndSource(tryNode)
	if aliasNode == nil || sourceNode == nil {
		return nil
	}

	bodyRange := optionalFlowBodyRange(tryNode)
	if bodyRange == nil {
		return nil
	}

	variableType := idx.NewTypeFromString("", currentModule.GetModuleString())
	variable := idx.NewOptionalFlowVariable(
		aliasNode.Content(sourceCode),
		variableType,
		idx.OptionalFlowInfo{
			Kind:             idx.OptionalFlowTryAlias,
			SourceExpression: strings.TrimSpace(sourceNode.Content(sourceCode)),
			SourceRange: idx.NewRangeFromTreeSitterPositions(
				sourceNode.StartPoint(),
				sourceNode.EndPoint(),
			),
		},
		currentModule.GetModuleString(),
		*docId,
		idx.NewRangeFromTreeSitterPositions(
			aliasNode.StartPoint(),
			aliasNode.EndPoint(),
		),
		*bodyRange,
	)

	return &variable
}

// nodeToCatchAliasVariable converts `catch excuse = optional` into a scoped
// local. C3 catch aliases always contain the Optional excuse, whose type is
// `fault`.
func (p *Parser) nodeToCatchAliasVariable(catchNode *sitter.Node, currentModule *idx.Module, docId *string, sourceCode []byte) *idx.Variable {
	aliasNode, _ := optionalFlowAliasAndSource(catchNode)
	if aliasNode == nil {
		return nil
	}

	bodyRange := optionalFlowBodyRange(catchNode)
	if bodyRange == nil {
		return nil
	}

	variable := idx.NewVariable(
		aliasNode.Content(sourceCode),
		idx.NewBaseTypeBuilder("fault", currentModule.GetModuleString()).Build(),
		currentModule.GetModuleString(),
		*docId,
		idx.NewRangeFromTreeSitterPositions(
			aliasNode.StartPoint(),
			aliasNode.EndPoint(),
		),
		*bodyRange,
	)

	return &variable
}

// optionalFlowAliasAndSource returns the alias identifier and source expression
// for assignment-form optional flow nodes.
func optionalFlowAliasAndSource(node *sitter.Node) (*sitter.Node, *sitter.Node) {
	var aliasNode *sitter.Node
	var sourceNode *sitter.Node
	seenEquals := false

	for i := 0; i < int(node.ChildCount()); i++ {
		child := node.Child(i)
		switch {
		case child.Type() == "=":
			seenEquals = true
		case !seenEquals && child.Type() == "ident":
			aliasNode = child
		case seenEquals && child.IsNamed():
			sourceNode = child
			return aliasNode, sourceNode
		}
	}

	return aliasNode, sourceNode
}

// optionalFlowBodyRange finds the compound statement controlled by the nearest
// optional-flow statement around an alias node.
//
// C3 allows assignment-form optional flow in both conditional branches and
// loops, such as `if (try value = optional)` and
// `while (try value = next())`. The alias is only valid inside the controlled
// compound body, so parser extraction stores that body range as the local
// variable's document range for later semantic resolution.
func optionalFlowBodyRange(node *sitter.Node) *idx.Range {
	for current := node.Parent(); current != nil; current = current.Parent() {
		if current.Type() != "if_stmt" && current.Type() != "while_stmt" {
			continue
		}

		body := childByType(current, "compound_stmt")
		if body == nil {
			return nil
		}

		bodyRange := idx.NewRangeFromTreeSitterPositions(body.StartPoint(), body.EndPoint())
		return &bodyRange
	}

	return nil
}
