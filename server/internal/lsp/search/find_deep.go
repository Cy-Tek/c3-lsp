package search

import (
	"sort"

	"github.com/pherrymason/c3-lsp/internal/lsp/search_params"
	"github.com/pherrymason/c3-lsp/pkg/symbols"
)

// There are two modes:
// InScope: Search first symbols defined in same scope as `position`. If not found, will search on root of module.
// InModuleRoot: Will only search symbols defined in the root. Will not go inside functions.
func findDeepFirst(identifier string, position symbols.Position, node symbols.Indexable, depth uint, limitSearchInScope bool, scopeMode search_params.ScopeMode) (symbols.Indexable, uint) {
	// Iterate first children with more children
	// when in InModuleRoot mode, ignore content of functions
	if scopeMode == search_params.InScope {
		nestedScopes := node.NestedScopes()
		if limitSearchInScope {
			if nearestScope := nearestContainingNestedScope(nestedScopes, position); nearestScope != nil {
				// Check the fn itself! Maybe we are searching for it!
				if nearestScope.GetName() == identifier {
					return nearestScope, depth
				}

				result, resultDepth := findDeepFirst(identifier, position, nearestScope, depth+1, limitSearchInScope, scopeMode)
				if result != nil {
					return result, resultDepth
				}
			}

			for _, child := range nestedScopes {
				if child.GetName() == identifier {
					return child, depth
				}
			}
		} else {
			for _, child := range nestedScopes {
				// Check the fn itself! Maybe we are searching for it!
				if child.GetName() == identifier {
					return child, depth
				}

				result, resultDepth := findDeepFirst(identifier, position, child, depth+1, limitSearchInScope, scopeMode)
				if result != nil {
					return result, resultDepth
				}
			}
		}
	}

	if depth == 0 || (scopeMode == search_params.InScope) {
		for _, child := range node.ChildrenWithoutScopes() {
			result, resultDepth := findDeepFirst(identifier, position, child, depth+1, limitSearchInScope, scopeMode)
			if result != nil {
				return result, resultDepth
			}
		}
	}

	if depth == 0 && scopeMode == search_params.InModuleRoot {
		for _, child := range node.Children() {
			if child.GetName() == identifier {
				return child, depth
			}
			if enum, ok := child.(*symbols.Enum); ok {
				for _, enumerator := range enum.GetEnumerators() {
					if enumerator.GetName() == identifier {
						return enumerator, depth + 1
					}
				}
			}
		}
		for _, child := range node.NestedScopes() {
			if child.GetName() == identifier {
				return child, depth
			}
		}
	}

	// All elements found in nestable symbols checked, check node itself
	if node.GetName() == identifier {
		_, ok := node.(*symbols.Module) // Modules will be searched later explicitly.
		if !ok {
			return node, depth
		}
	}

	return nil, depth
}

// nearestContainingNestedScope selects the nested scope that most likely owns
// position when speculative or broken parses leave sibling function ranges
// overlapping. A valid C3 cursor can only be inside one sibling function body,
// so the scope that starts closest before the cursor is searched for locals
// before any earlier over-wide scope.
func nearestContainingNestedScope(nestedScopes []symbols.Indexable, position symbols.Position) symbols.Indexable {
	containing := make([]symbols.Indexable, 0, len(nestedScopes))
	for _, child := range nestedScopes {
		if child.GetDocumentRange().HasPosition(position) {
			containing = append(containing, child)
		}
	}
	if len(containing) == 0 {
		return nil
	}

	sort.SliceStable(containing, func(i, j int) bool {
		left := containing[i].GetDocumentRange()
		right := containing[j].GetDocumentRange()
		if left.Start != right.Start {
			return positionAfter(left.Start, right.Start)
		}

		return rangeSpan(left) < rangeSpan(right)
	})

	return containing[0]
}

func positionAfter(left symbols.Position, right symbols.Position) bool {
	if left.Line != right.Line {
		return left.Line > right.Line
	}

	return left.Character > right.Character
}

func rangeSpan(sourceRange symbols.Range) uint {
	lineSpan := sourceRange.End.Line - sourceRange.Start.Line
	characterSpan := sourceRange.End.Character
	if sourceRange.End.Character >= sourceRange.Start.Character {
		characterSpan = sourceRange.End.Character - sourceRange.Start.Character
	}

	return lineSpan*1_000_000 + characterSpan
}
