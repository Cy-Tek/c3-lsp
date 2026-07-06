package parser

import (
	"strings"

	idx "github.com/pherrymason/c3-lsp/pkg/symbols"
	sitter "github.com/smacker/go-tree-sitter"
)

func (p *Parser) variableDeclarationNodeToVariable(declarationNode *sitter.Node, currentModule *idx.Module, docId *string, sourceCode []byte) []*idx.Variable {
	var variables []*idx.Variable
	//var typeNodeContent string
	var vType idx.Type
	attributes := directAttributes(declarationNode, sourceCode)
	compileTimeTypeInfo, hasCompileTimeTypeInfo := compileTimeTypeInfoForDeclaration(declarationNode, sourceCode)

	//fmt.Println(declarationNode.ChildCount())
	//fmt.Println(declarationNode)
	//fmt.Println(declarationNode.Content(sourceCode))
	//fmt.Println("----")

	for i := uint32(0); i < declarationNode.ChildCount(); i++ {
		n := declarationNode.Child(int(i))
		//fmt.Println(i, ":", n.Type(), ":: ", n.Content(sourceCode), ":: has errors: ", n.HasError())
		switch n.Type() {
		case "type":
			//typeNodeContent = n.Content(sourceCode)
			vType = p.typeNodeToType(n, currentModule, sourceCode)
		case "ident":
			variableName := n.Content(sourceCode)
			variable := newDeclarationVariable(
				variableName,
				vType,
				compileTimeTypeInfo,
				hasCompileTimeTypeInfo,
				//idx.NewTypeFromString(typeNodeContent, moduleName), // <-- moduleName is potentially wrong
				currentModule.GetModuleString(),
				*docId,
				idx.NewRangeFromTreeSitterPositions(
					n.StartPoint(),
					n.EndPoint(),
				),
				idx.NewRangeFromTreeSitterPositions(
					declarationNode.StartPoint(),
					declarationNode.EndPoint()),
			)
			variable.SetAttributes(attributes)
			variables = append(variables, &variable)
		case "identifier_list":
			for j := 0; j < int(n.ChildCount()); j++ {

				bn := n.Child(j)
				if bn.Type() != "ident" {
					continue
				}
				variableName := bn.Content(sourceCode)
				variable := newDeclarationVariable(
					variableName,
					vType,
					compileTimeTypeInfo,
					hasCompileTimeTypeInfo,
					//idx.NewTypeFromString(typeNodeContent, moduleName), // <-- moduleName is potentially wrong
					currentModule.GetModuleString(),
					*docId,
					idx.NewRangeFromTreeSitterPositions(
						bn.StartPoint(),
						bn.EndPoint(),
					),
					idx.NewRangeFromTreeSitterPositions(
						declarationNode.StartPoint(),
						declarationNode.EndPoint()),
				)
				variable.SetAttributes(attributes)
				variables = append(variables, &variable)
			}
		case ";":
			if n.HasError() && len(variables) > 0 {
				// Last variable is incomplete, remove it
				variables = variables[:len(variables)-1]
			}

		}

	}

	return variables
}

// varDeclarationNodeToVariable converts a C3 `var name = expr` declaration into
// a scoped local Variable.
//
// Unlike typed declarations, `var` declarations do not carry an explicit type
// node. The returned variable therefore keeps a placeholder Type while retaining
// any initializer metadata that later search phases can refine.
func (p *Parser) varDeclarationNodeToVariable(declarationNode *sitter.Node, currentModule *idx.Module, docId *string, sourceCode []byte) *idx.Variable {
	nameNode := declarationNode.ChildByFieldName("name")
	if nameNode == nil {
		return nil
	}

	compileTimeTypeInfo, hasCompileTimeTypeInfo := compileTimeTypeInfoForDeclaration(declarationNode, sourceCode)
	attributes := directAttributes(declarationNode, sourceCode)
	variable := newDeclarationVariable(
		nameNode.Content(sourceCode),
		idx.Type{},
		compileTimeTypeInfo,
		hasCompileTimeTypeInfo,
		currentModule.GetModuleString(),
		*docId,
		idx.NewRangeFromTreeSitterPositions(
			nameNode.StartPoint(),
			nameNode.EndPoint(),
		),
		idx.NewRangeFromTreeSitterPositions(
			declarationNode.StartPoint(),
			declarationNode.EndPoint(),
		),
	)
	variable.SetAttributes(attributes)

	return &variable
}

// newDeclarationVariable creates a local declaration symbol and attaches
// compile-time type metadata when the declared name and initializer make that
// safe.
//
// The marker is restricted to `$`-prefixed names so ordinary runtime locals do
// not accidentally become `Type::` reflection receivers merely because their
// initializer text resembles a compile-time builtin.
func newDeclarationVariable(
	name string,
	variableType idx.Type,
	compileTimeTypeInfo idx.CompileTimeTypeInfo,
	hasCompileTimeTypeInfo bool,
	module string,
	docId string,
	idRange idx.Range,
	docRange idx.Range,
) idx.Variable {
	if hasCompileTimeTypeInfo && strings.HasPrefix(name, "$") {
		return idx.NewCompileTimeTypeVariable(name, variableType, compileTimeTypeInfo, module, docId, idRange, docRange)
	}

	return idx.NewVariable(name, variableType, module, docId, idRange, docRange)
}

// compileTimeTypeInfoForDeclaration recognizes local declarations initialized
// from C3 compile-time type builtins such as `$Typefrom(...)`.
//
// This intentionally records only the fact that the value is type-shaped. It
// does not attempt to evaluate the macro expression or infer the concrete
// target kind; later semantic passes can use SourceExpression if they need that
// precision.
func compileTimeTypeInfoForDeclaration(declarationNode *sitter.Node, sourceCode []byte) (idx.CompileTimeTypeInfo, bool) {
	rightNode := firstDescendantByFieldName(declarationNode, "right")
	if rightNode == nil {
		return idx.CompileTimeTypeInfo{}, false
	}

	sourceExpression := strings.TrimSpace(rightNode.Content(sourceCode))
	if !isCompileTimeTypeInitializer(sourceExpression) {
		return idx.CompileTimeTypeInfo{}, false
	}

	return idx.CompileTimeTypeInfo{
		SourceExpression: sourceExpression,
		SourceRange: idx.NewRangeFromTreeSitterPositions(
			rightNode.StartPoint(),
			rightNode.EndPoint(),
		),
	}, true
}

// firstDescendantByFieldName finds the first child field named fieldName within
// node.
//
// Tree-sitter field lookup is local to a node, but declaration initializers are
// nested below assignment-expression nodes. A small recursive walk keeps the
// caller independent of that grammar detail while still using structured CST
// fields rather than scanning the whole declaration text.
func firstDescendantByFieldName(node *sitter.Node, fieldName string) *sitter.Node {
	if node == nil {
		return nil
	}
	if child := node.ChildByFieldName(fieldName); child != nil {
		return child
	}

	for i := uint32(0); i < node.ChildCount(); i++ {
		if child := firstDescendantByFieldName(node.Child(int(i)), fieldName); child != nil {
			return child
		}
	}

	return nil
}

// isCompileTimeTypeInitializer reports whether expression calls a C3 builtin
// that returns a compile-time type value.
func isCompileTimeTypeInitializer(expression string) bool {
	for _, builtin := range []string{"$Typefrom", "$Typeof"} {
		if !strings.HasPrefix(expression, builtin) {
			continue
		}
		remainder := strings.TrimSpace(strings.TrimPrefix(expression, builtin))
		return strings.HasPrefix(remainder, "(")
	}

	return false
}

/*
		const_declaration: $ => seq(
	      'const',
	      field('type', optional($.type)),
	      $.const_ident,
	      optional($.attributes),
	      optional($._assign_right_expr),
	      ';'
	    )
*/
func (p *Parser) nodeToConstant(node *sitter.Node, currentModule *idx.Module, docId *string, sourceCode []byte) idx.Variable {
	var constant idx.Variable
	var typeNodeContent string
	var idNode *sitter.Node

	//fmt.Println(node.ChildCount())
	//fmt.Println(node)
	//fmt.Println(node.Content(sourceCode))

	for i := uint32(0); i < node.ChildCount(); i++ {
		n := node.Child(int(i))
		switch n.Type() {
		case "type":
			typeNodeContent = n.Content(sourceCode)

		case "const_ident":
			idNode = n
		}
	}

	constant = idx.NewConstant(
		idNode.Content(sourceCode),
		idx.NewTypeFromString(typeNodeContent, currentModule.GetModuleString()), // <-- moduleName is potentially wrong
		currentModule.GetModuleString(),
		*docId,
		idx.NewRangeFromTreeSitterPositions(
			idNode.StartPoint(),
			idNode.EndPoint(),
		),
		idx.NewRangeFromTreeSitterPositions(
			node.StartPoint(),
			node.EndPoint()),
	)
	constant.SetAttributes(directAttributes(node, sourceCode))

	return constant
}
