package parser

import (
	"sort"

	"github.com/pherrymason/c3-lsp/internal/lsp/cst"
	"github.com/pherrymason/c3-lsp/pkg/cast"
	"github.com/pherrymason/c3-lsp/pkg/document"
	"github.com/pherrymason/c3-lsp/pkg/parser/queries"
	idx "github.com/pherrymason/c3-lsp/pkg/symbols"
	"github.com/pherrymason/c3-lsp/pkg/symbols_table"
	sitter "github.com/smacker/go-tree-sitter"
	"github.com/tliron/commonlog"
)

type Parser struct {
	logger commonlog.Logger
	//pendingToResolve symbols_table.PendingToResolve
}

func NewParser(logger commonlog.Logger) Parser {
	return Parser{
		logger: logger,
		//pendingToResolve: symbols_table.NewPendingToResolve(),
	}
}

func (p *Parser) ClearProject() {
	// p.pendingToResolve = symbols_table.NewPendingToResolve()
}

func (p *Parser) ParseSymbols(doc *document.Document) (symbols_table.UnitModules, symbols_table.PendingToResolve) {
	parsedModules := symbols_table.NewParsedModules(&doc.URI)
	pendingToResolve := symbols_table.NewPendingToResolve()
	//fmt.Println(doc.URI, doc.ContextSyntaxTree.RootNode())

	/*
		q, err := sitter.NewQuery([]byte(query), cst.GetLanguage())
		if err != nil {
			panic(err)
		}
		qc := sitter.NewQueryCursor()
		qc.Exec(q, doc.ContextSyntaxTree.RootNode())*/
	qc := cst.RunQuery(queries.SymbolsQuery, doc.ContextSyntaxTree.RootNode())
	sourceCode := []byte(doc.SourceCode.Text)
	//fmt.Println(doc.URI, " ", doc.ContextSyntaxTree.RootNode())
	//fmt.Println(doc.ContextSyntaxTree.RootNode().Content(sourceCode))
	//parsed := fmt.Sprint(doc.URI, " ", doc.ContextSyntaxTree.RootNode())
	//fmt.Println(parsed)
	var moduleSymbol *idx.Module
	anonymousModuleName := true
	lastModuleName := ""
	var lastDocComment *idx.DocComment = nil
	//subtyptingToResolve := []StructWithSubtyping{}

	captures := []*sitter.Node{}
	for {
		m, ok := qc.NextMatch()
		if !ok {
			break
		}

		for _, c := range m.Captures {
			captures = append(captures, c.Node)
		}
	}

	sort.SliceStable(captures, func(i, j int) bool {
		left := captures[i]
		right := captures[j]
		if left.StartByte() == right.StartByte() {
			return left.EndByte() < right.EndByte()
		}

		return left.StartByte() < right.StartByte()
	})

	for _, node := range captures {
		nodeType := node.Type()
		nodeEndPoint := idx.NewPositionFromTreeSitterPoint(node.EndPoint())

		if nodeType != "module_declaration" && nodeType != "doc_comment" && moduleSymbol == nil {
			moduleSymbol = parsedModules.GetOrInitModule(
				lastModuleName,
				&doc.URI,
				doc.ContextSyntaxTree.RootNode(),
				anonymousModuleName,
			)
		}

		switch nodeType {
		case "doc_comment":
			lastDocComment = cast.ToPtr(p.nodeToDocComment(node, sourceCode))
		case "module_declaration":
			anonymousModuleName = false
			start := declarationRange(node).Start
			if moduleSymbol != nil {
				moduleSymbol.SetEndPosition(start)
			}
			module, _, _ := p.nodeToModule(doc, node, sourceCode)
			lastModuleName = module.GetName()
			moduleSymbol = parsedModules.UpdateOrInitModule(
				module,
				doc.ContextSyntaxTree.RootNode(),
			)

			moduleSymbol.SetStartPosition(start)
			moduleSymbol.ChangeModule(lastModuleName)

			if lastDocComment != nil {
				moduleSymbol.SetDocComment(lastDocComment)
			}

		case "import_declaration":
			imports := p.nodeToImport(doc, node, sourceCode)
			moduleSymbol.AddImportDeclarations(imports)

		case "declaration":
			variables := p.variableDeclarationNodeToVariable(node, moduleSymbol, &doc.URI, sourceCode)
			moduleSymbol.AddVariables(variables)
			pendingToResolve.AddVariableType(variables, moduleSymbol)

			if lastDocComment != nil {
				for _, v := range variables {
					v.SetDocComment(lastDocComment)
				}
			}

		case "func_definition", "func_declaration":
			function, err := p.nodeToFunction(node, moduleSymbol, &doc.URI, sourceCode)
			if err == nil {
				moduleSymbol.AddFunction(&function)
				pendingToResolve.AddFunctionTypes(&function, moduleSymbol)

				if lastDocComment != nil {
					function.SetDocComment(lastDocComment)
				}
			}

		case "enum_declaration":
			enum := p.nodeToEnum(node, moduleSymbol, &doc.URI, sourceCode)
			moduleSymbol.AddEnum(&enum)

			if lastDocComment != nil {
				enum.SetDocComment(lastDocComment)
			}

		case "constdef_declaration":
			constdef := p.nodeToConstDef(node, moduleSymbol, &doc.URI, sourceCode)
			moduleSymbol.AddConstDef(&constdef)

			if lastDocComment != nil {
				constdef.SetDocComment(lastDocComment)
			}

		case "struct_declaration":
			strukt, membersNeedingSubtypingResolve := p.nodeToStruct(node, moduleSymbol, &doc.URI, sourceCode)
			moduleSymbol.AddStruct(&strukt)
			if len(membersNeedingSubtypingResolve) > 0 {
				pendingToResolve.AddStructSubtype(&strukt, membersNeedingSubtypingResolve)
			}

			pendingToResolve.AddStructMemberTypes(&strukt, moduleSymbol)

			if lastDocComment != nil {
				strukt.SetDocComment(lastDocComment)
			}

		case "bitstruct_declaration":
			bitstruct := p.nodeToBitStruct(node, moduleSymbol, &doc.URI, sourceCode)
			moduleSymbol.AddBitstruct(&bitstruct)

			if lastDocComment != nil {
				bitstruct.SetDocComment(lastDocComment)
			}

			// TODO: @0.7.7 rename internal methods/structs from Def -> Alias
		case "alias_declaration":
			def := p.nodeToDef(node, moduleSymbol, &doc.URI, sourceCode)
			moduleSymbol.AddDef(&def)
			pendingToResolve.AddDefType(&def, moduleSymbol)

			if lastDocComment != nil {
				def.SetDocComment(lastDocComment)
			}

			// TODO: @0.7.7 rename internal methods/structs from Distinct  -> TypeDef
		case "typedef_declaration":
			distinct := p.nodeToDistinct(node, moduleSymbol, &doc.URI, sourceCode)
			moduleSymbol.AddDistinct(&distinct)
			pendingToResolve.AddDistinctType(&distinct, moduleSymbol)

			if lastDocComment != nil {
				distinct.SetDocComment(lastDocComment)
			}

		case "const_declaration":
			_const := p.nodeToConstant(node, moduleSymbol, &doc.URI, sourceCode)
			moduleSymbol.AddVariable(&_const)

			if lastDocComment != nil {
				_const.SetDocComment(lastDocComment)
			}

			// TODO: @0.7.7 rename internal methods/structs from Fault -> FaultDef
		case "faultdef_declaration":
			fault := p.nodeToFault(node, moduleSymbol, &doc.URI, sourceCode)
			moduleSymbol.AddFault(&fault)

			if lastDocComment != nil {
				fault.SetDocComment(lastDocComment)
			}

		case "interface_declaration":
			interf := p.nodeToInterface(node, moduleSymbol, &doc.URI, sourceCode)
			moduleSymbol.AddInterface(&interf)

			if lastDocComment != nil {
				interf.SetDocComment(lastDocComment)
			}

		case "macro_declaration":
			macro, err := p.nodeToMacro(node, moduleSymbol, &doc.URI, sourceCode)
			if err == nil {
				moduleSymbol.AddFunction(&macro)

				if lastDocComment != nil {
					macro.SetDocComment(lastDocComment)
				}
			}
		default:
			// TODO test that module ends up with wrong endPosition
			// when this source code:
			// int variable = 3;
			// fn void main() {
			// int value = 4;
			// v
			// }
			lastDocComment = nil
			continue
		}

		if nodeType != "doc_comment" {
			// Ensure the next node won't receive the same doc comment
			lastDocComment = nil
			moduleSymbol.SetEndPosition(nodeEndPoint)
		}
	}

	if moduleSymbol != nil {
		moduleSymbol.SetEndPosition(
			idx.NewPositionFromTreeSitterPoint(
				doc.ContextSyntaxTree.RootNode().EndPoint(),
			),
		)
	}

	// Try to resolve as many types as possible
	//p.resolveTypes(&parsedModules)
	return parsedModules, pendingToResolve
}

// FindVariableDeclarations extracts function-local symbols that behave like
// variables for scope lookup and completion.
//
// Ordinary local declarations and local const declarations share the same
// function scope in C3, so both are returned as Variable symbols. Const
// declarations keep CompletionItemKindConstant through nodeToConstant while
// ordinary locals keep CompletionItemKindVariable through
// variableDeclarationNodeToVariable. The caller appends parameters and foreach
// binders around this result, so this helper only scans declaration statements
// that appear in the function or macro body node it receives.
func (p *Parser) FindVariableDeclarations(node *sitter.Node, moduleName string, currentModule *idx.Module, docId *string, sourceCode []byte) []*idx.Variable {
	qc := cst.RunQuery(queries.LocalVarDeclQuery, node)

	var variables []*idx.Variable
	found := make(map[string]bool)
	//sourceCode := []byte(doc.Content)
	for {
		m, ok := qc.NextMatch()
		if !ok {
			break
		}
		// Apply predicates filtering
		m = qc.FilterPredicates(m, sourceCode)
		for _, c := range m.Captures {
			content := c.Node.Content(sourceCode)

			if _, exists := found[content]; !exists {
				found[content] = true
				funcVariables := p.localDeclarationNodeToVariables(c.Node, currentModule, docId, sourceCode)

				variables = append(variables, funcVariables...)
			}
		}
	}

	variables = append(variables, p.findForeachVariables(node, currentModule, docId, sourceCode)...)
	variables = append(variables, p.findOptionalFlowVariables(node, currentModule, docId, sourceCode)...)

	return variables
}

// localDeclarationNodeToVariables converts the local declaration node captured
// by LocalVarDeclQuery into one or more scoped Variable symbols.
//
// A C3 declaration can introduce multiple ordinary locals (`int a, b;`), while
// a const declaration introduces one immutable local. Returning a slice keeps
// FindVariableDeclarations agnostic to the concrete declaration form and lets
// future local declaration kinds reuse the same query path without changing the
// completion scope code.
func (p *Parser) localDeclarationNodeToVariables(node *sitter.Node, currentModule *idx.Module, docId *string, sourceCode []byte) []*idx.Variable {
	switch node.Type() {
	case "declaration":
		return p.variableDeclarationNodeToVariable(node, currentModule, docId, sourceCode)
	case "var_declaration":
		variable := p.varDeclarationNodeToVariable(node, currentModule, docId, sourceCode)
		if variable == nil {
			return nil
		}
		return []*idx.Variable{variable}
	case "const_declaration":
		constant := p.nodeToConstant(node, currentModule, docId, sourceCode)
		return []*idx.Variable{&constant}
	default:
		return nil
	}
}
