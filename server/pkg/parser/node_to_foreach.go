package parser

import (
	"strings"

	idx "github.com/pherrymason/c3-lsp/pkg/symbols"
	sitter "github.com/smacker/go-tree-sitter"
)

// findForeachVariables walks node and returns locals introduced by foreach
// binders inside that subtree.
//
// Foreach variables are not represented as ordinary declaration nodes in the C3
// CST, so they need an extraction path beside the normal local declaration
// query. The resulting variables keep the collection expression metadata needed
// for later project-wide type refinement.
func (p *Parser) findForeachVariables(node *sitter.Node, currentModule *idx.Module, docId *string, sourceCode []byte) []*idx.Variable {
	var variables []*idx.Variable
	p.collectForeachVariables(node, currentModule, docId, sourceCode, &variables)

	return variables
}

// collectForeachVariables is an accumulator-style DFS used by
// findForeachVariables. It avoids rebuilding intermediate slices at every tree
// level while scanning function bodies for foreach conditions.
func (p *Parser) collectForeachVariables(node *sitter.Node, currentModule *idx.Module, docId *string, sourceCode []byte, variables *[]*idx.Variable) {
	if node == nil {
		return
	}

	if node.Type() == "foreach_cond" {
		*variables = append(*variables, p.nodeToForeachVariables(node, currentModule, docId, sourceCode)...)
	}

	for i := 0; i < int(node.ChildCount()); i++ {
		p.collectForeachVariables(node.Child(i), currentModule, docId, sourceCode, variables)
	}
}

// nodeToForeachVariables converts a foreach condition into local variables
// introduced by its value binders.
//
// For `foreach (&pixel : self.entries)`, the binder declaration range is
// `&pixel`, the identifier range is `pixel`, and the collection expression range
// is `self.entries`. The type starts as a placeholder because the concrete item
// type can depend on imported generic containers. In indexed forms such as
// `foreach (i, pixel : self.entries)`, both binders become locals, but only the
// final binder receives foreach collection metadata.
func (p *Parser) nodeToForeachVariables(foreachCond *sitter.Node, currentModule *idx.Module, docId *string, sourceCode []byte) []*idx.Variable {
	collectionNode := foreachCond.ChildByFieldName("collection")
	if collectionNode == nil {
		return nil
	}

	collectionText := strings.TrimSpace(collectionNode.Content(sourceCode))
	valueNodes := directChildrenByType(foreachCond, "foreach_var")
	variables := make([]*idx.Variable, 0, len(valueNodes))
	for index, valueNode := range valueNodes {
		identifierNode := childByType(valueNode, "ident")
		if identifierNode == nil {
			continue
		}

		variableType := idx.NewTypeFromString("", currentModule.GetModuleString())
		if index < len(valueNodes)-1 {
			variableType = idx.NewBaseTypeBuilder("usz", currentModule.GetModuleString()).Build()
		}

		variable := idx.NewVariable(
			identifierNode.Content(sourceCode),
			variableType,
			currentModule.GetModuleString(),
			*docId,
			idx.NewRangeFromTreeSitterPositions(
				identifierNode.StartPoint(),
				identifierNode.EndPoint(),
			),
			idx.NewRangeFromTreeSitterPositions(
				valueNode.StartPoint(),
				valueNode.EndPoint(),
			),
		)

		if index == len(valueNodes)-1 {
			variable = idx.NewForeachVariable(
				identifierNode.Content(sourceCode),
				variableType,
				idx.ForeachInfo{
					CollectionExpression: collectionText,
					CollectionRange: idx.NewRangeFromTreeSitterPositions(
						collectionNode.StartPoint(),
						collectionNode.EndPoint(),
					),
					ByReference: foreachBinderIsReference(valueNode, sourceCode),
				},
				currentModule.GetModuleString(),
				*docId,
				idx.NewRangeFromTreeSitterPositions(
					identifierNode.StartPoint(),
					identifierNode.EndPoint(),
				),
				idx.NewRangeFromTreeSitterPositions(
					valueNode.StartPoint(),
					valueNode.EndPoint(),
				),
			)
		}

		variables = append(variables, &variable)
	}

	return variables
}

// foreachBinderIsReference reports whether a foreach_var uses `&`.
func foreachBinderIsReference(valueNode *sitter.Node, sourceCode []byte) bool {
	valueText := strings.TrimSpace(valueNode.Content(sourceCode))
	return strings.HasPrefix(valueText, "&")
}
