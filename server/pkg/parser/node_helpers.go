package parser

import (
	idx "github.com/pherrymason/c3-lsp/pkg/symbols"
	sitter "github.com/smacker/go-tree-sitter"
)

// childByType returns the first direct child with the requested tree-sitter type.
func childByType(node *sitter.Node, nodeType string) *sitter.Node {
	for i := 0; i < int(node.ChildCount()); i++ {
		child := node.Child(i)
		if child.Type() == nodeType {
			return child
		}
	}

	return nil
}

// directChildrenByType returns all direct children with the requested
// tree-sitter type, preserving source order.
func directChildrenByType(node *sitter.Node, nodeType string) []*sitter.Node {
	children := []*sitter.Node{}
	for i := 0; i < int(node.ChildCount()); i++ {
		child := node.Child(i)
		if child.Type() == nodeType {
			children = append(children, child)
		}
	}

	return children
}

// containsNodeType reports whether a node or any descendant has the requested
// tree-sitter type, which is useful for avoiding symbols from recovered syntax.
func containsNodeType(node *sitter.Node, nodeType string) bool {
	if node.Type() == nodeType {
		return true
	}

	for i := 0; i < int(node.ChildCount()); i++ {
		if containsNodeType(node.Child(i), nodeType) {
			return true
		}
	}

	return false
}

// declarationRange returns the source range for a declaration node without
// treating a leading doc comment as part of the symbol declaration.
func declarationRange(node *sitter.Node) idx.Range {
	start := node.StartPoint()
	for i := 0; i < int(node.ChildCount()); i++ {
		child := node.Child(i)
		if child.Type() == "doc_comment" {
			continue
		}

		start = child.StartPoint()
		break
	}

	return idx.NewRangeFromTreeSitterPositions(start, node.EndPoint())
}
