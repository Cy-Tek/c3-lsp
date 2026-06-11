package parser

import (
	idx "github.com/pherrymason/c3-lsp/pkg/symbols"
	sitter "github.com/smacker/go-tree-sitter"
)

// nodeToConstDef converts a C3 constdef CST node into a constdef symbol.
//
// Constdefs use the grammar's enum_body and enum_constant nodes, but they are
// modeled separately from enums because C3 treats them as typedef-like constant
// sets with explicit values and gaps. Constant values are preserved as source
// text for future hover and semantic work.
func (p *Parser) nodeToConstDef(node *sitter.Node, currentModule *idx.Module, docId *string, sourceCode []byte) idx.ConstDef {
	baseType := ""
	var constants []*idx.ConstDefConstant

	module := currentModule.GetModuleString()
	constDefRange := declarationRange(node)

	nameNode := node.ChildByFieldName("name")
	name := ""
	idRange := idx.NewRange(0, 0, 0, 0)
	if nameNode != nil {
		name = nameNode.Content(sourceCode)
		idRange = idx.NewRangeFromTreeSitterPositions(nameNode.StartPoint(), nameNode.EndPoint())
	}

	for i := 0; i < int(node.ChildCount()); i++ {
		n := node.Child(i)
		switch n.Type() {
		case "enum_spec":
			typeNode := n.ChildByFieldName("type")
			if typeNode != nil {
				baseType = typeNode.Content(sourceCode)
			}

		case "enum_body":
			for i := 0; i < int(n.ChildCount()); i++ {
				constantNode := n.Child(i)
				if constantNode.Type() != "enum_constant" {
					continue
				}

				constantName := constantNode.ChildByFieldName("name")
				if constantName == nil {
					continue
				}

				value := ""
				valueNode := constantNode.ChildByFieldName("right")
				if valueNode != nil {
					value = valueNode.Content(sourceCode)
				}

				constants = append(constants, idx.NewConstDefConstant(
					constantName.Content(sourceCode),
					value,
					name,
					module,
					*docId,
					idx.NewRangeFromTreeSitterPositions(constantName.StartPoint(), constantName.EndPoint()),
					idx.NewRangeFromTreeSitterPositions(constantNode.StartPoint(), constantNode.EndPoint()),
				))
			}
		}
	}

	constdef := idx.NewConstDef(
		name,
		baseType,
		[]*idx.ConstDefConstant{},
		module,
		*docId,
		idRange,
		constDefRange,
	)

	constdef.AddConstants(constants)
	constdef.SetAttributes(directAttributes(node, sourceCode))

	return constdef
}
