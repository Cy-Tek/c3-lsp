package search

import (
	"regexp"
	"strings"

	l "github.com/pherrymason/c3-lsp/internal/lsp/project_state"
	"github.com/pherrymason/c3-lsp/pkg/document"
	"github.com/pherrymason/c3-lsp/pkg/document/sourcecode"
	"github.com/pherrymason/c3-lsp/pkg/option"
	"github.com/pherrymason/c3-lsp/pkg/symbols"
)

// lexicalReceiverTypeForBareAccess finds the declared type of a simple local
// receiver used in a bare member-access completion such as `value.`.
//
// This deliberately stays narrow: it scans only text before the cursor and only
// recognizes obvious C3 local declarations where the receiver identifier is the
// declared name, plus method `self` parameters whose type is carried by the
// method receiver. It is a recovery seam for incomplete-code states where parser
// symbol extraction has lost function-local variables; ambiguous cases return
// None so callers can fall back to parser-backed lookup.
func lexicalReceiverTypeForBareAccess(doc *document.Document, cursorPos symbols.Position, receiver string) option.Option[string] {
	typeExpr := lexicalReceiverTypeExpressionForBareAccess(doc, cursorPos, receiver)
	if typeExpr.IsNone() {
		return option.None[string]()
	}

	typeName, ok := firstTypeName(typeExpr.Get())
	if !ok {
		return option.None[string]()
	}

	return option.Some(typeName)
}

// lexicalReceiverSemanticTypeForBareAccess returns a best-effort semantic type
// for the same incomplete-code receiver declarations handled by
// lexicalReceiverTypeForBareAccess. Unlike the textual helper, it preserves
// generic arguments such as `List{Answers}` so callers can substitute generic
// method parameters against the concrete receiver instance.
func lexicalReceiverSemanticTypeForBareAccess(doc *document.Document, cursorPos symbols.Position, receiver string) option.Option[symbols.Type] {
	typeExpr := lexicalReceiverTypeExpressionForBareAccess(doc, cursorPos, receiver)
	if typeExpr.IsNone() {
		return option.None[symbols.Type]()
	}

	return lexicalTypeFromExpression(typeExpr.Get())
}

// lexicalReceiverTypeExpressionForBareAccess finds the raw type expression of a
// simple local receiver used in incomplete member-access contexts.
func lexicalReceiverTypeExpressionForBareAccess(doc *document.Document, cursorPos symbols.Position, receiver string) option.Option[string] {
	if receiver == "" {
		return option.None[string]()
	}

	cursorOffset := cursorPos.IndexIn(doc.SourceCode.Text)
	if cursorOffset <= 0 || cursorOffset > len(doc.SourceCode.Text) {
		return option.None[string]()
	}

	beforeCursor := doc.SourceCode.Text[:cursorOffset]
	if receiver == "self" {
		if receiverType := lexicalSelfReceiverTypeForBareAccess(beforeCursor); receiverType.IsSome() {
			return receiverType
		}
	}

	declarationPattern := regexp.MustCompile(`(?m)([A-Za-z_$][A-Za-z0-9_$]*(?:::[A-Za-z_$][A-Za-z0-9_$]*)?(?:\s*\{[^;\n]*\})?(?:\s*[\*\?])?)\s+` + regexp.QuoteMeta(receiver) + `\s*(?:[=;,)])`)
	matches := declarationPattern.FindAllStringSubmatch(beforeCursor, -1)
	if len(matches) == 0 {
		return option.None[string]()
	}

	typeExpr := strings.TrimSpace(matches[len(matches)-1][1])
	if typeExpr == "" {
		return option.None[string]()
	}

	return option.Some(typeExpr)
}

// lexicalTypeFromExpression parses the small type-expression subset recognized
// by lexicalReceiverTypeExpressionForBareAccess.
func lexicalTypeFromExpression(typeExpr string) option.Option[symbols.Type] {
	typeExpr = strings.TrimSpace(typeExpr)
	if typeExpr == "" {
		return option.None[symbols.Type]()
	}

	optional := false
	if strings.HasSuffix(typeExpr, "?") {
		optional = true
		typeExpr = strings.TrimSpace(strings.TrimSuffix(typeExpr, "?"))
	}

	pointerCount := 0
	for strings.HasSuffix(typeExpr, "*") {
		pointerCount++
		typeExpr = strings.TrimSpace(strings.TrimSuffix(typeExpr, "*"))
	}

	typeName, ok := firstTypeName(typeExpr)
	if !ok {
		return option.None[symbols.Type]()
	}

	moduleName := ""
	if lastSep := strings.LastIndex(typeName, "::"); lastSep >= 0 {
		moduleName = typeName[:lastSep]
		typeName = typeName[lastSep+2:]
	}

	genericArguments := lexicalGenericArgumentsFromExpression(typeExpr)
	if len(genericArguments) > 0 {
		return option.Some(symbols.NewTypeWithGeneric(false, optional, typeName, pointerCount, genericArguments, moduleName))
	}

	if optional {
		return option.Some(symbols.NewOptionalType(false, typeName, pointerCount, false, false, option.None[int](), moduleName))
	}

	return option.Some(symbols.NewType(false, typeName, pointerCount, false, false, option.None[int](), moduleName))
}

// lexicalGenericArgumentsFromExpression extracts comma-separated generic
// arguments from a simple `Container{Arg}` type expression.
func lexicalGenericArgumentsFromExpression(typeExpr string) []symbols.Type {
	open := strings.IndexByte(typeExpr, '{')
	close := strings.LastIndexByte(typeExpr, '}')
	if open < 0 || close <= open {
		return nil
	}

	argsText := typeExpr[open+1 : close]
	parts := strings.Split(argsText, ",")
	genericArguments := make([]symbols.Type, 0, len(parts))
	for _, part := range parts {
		genericType := lexicalTypeFromExpression(part)
		if genericType.IsSome() {
			genericArguments = append(genericArguments, genericType.Get())
		}
	}

	return genericArguments
}

// lexicalSelfReceiverTypeForBareAccess finds the receiver type from the nearest
// method declaration before a bare `self.` completion. Method parameters may be
// written as `&self`, so there is no local `Type self` declaration for the
// ordinary lexical declaration scan to find; the type lives in `Type.method`.
func lexicalSelfReceiverTypeForBareAccess(beforeCursor string) option.Option[string] {
	methodPattern := regexp.MustCompile(`(?ms)(?:^|\n)\s*(?:fn|macro)\s+[^{;\n]*?([A-Za-z_$][A-Za-z0-9_$]*(?:::[A-Za-z_$][A-Za-z0-9_$]*)?(?:\s*[\*\?])?)\s*\.\s*[@$#]?[A-Za-z_$][A-Za-z0-9_$]*\s*\([^)]*(?:&\s*)?self(?:\s*[,)]|$)`)
	matches := methodPattern.FindAllStringSubmatch(beforeCursor, -1)
	if len(matches) == 0 {
		return option.None[string]()
	}

	typeName := strings.TrimSpace(matches[len(matches)-1][1])
	typeName = strings.TrimRight(typeName, "*?")
	if typeName == "" {
		return option.None[string]()
	}

	return option.Some(typeName)
}

// lexicalReceiverIndexableForAccess resolves a simple textual receiver type into
// the indexed type declaration used by member/method completion.
//
// It is intentionally used only when parser-backed lookup is fragile or has
// failed for an incomplete access expression. That keeps normal completion
// behavior parser-driven while giving `receiver.` and `receiver.prefix`
// completion states a cheap rescue path before returning fallback suggestions.
func (s *Search) lexicalReceiverIndexableForAccess(
	doc *document.Document,
	cursorPos symbols.Position,
	state *l.ProjectState,
	symbolInPosition sourcecode.Word,
) option.Option[symbols.Indexable] {
	receiverBeforeSymbol := previousAccessPath(symbolInPosition)
	if receiverBeforeSymbol.IsNone() {
		return option.None[symbols.Indexable]()
	}

	receiver := receiverBeforeSymbol.Get().Text()
	receiverType := lexicalReceiverTypeForBareAccess(doc, cursorPos, receiver)
	if receiverType.IsNone() {
		return option.None[symbols.Indexable]()
	}

	for _, fqn := range lexicalReceiverTypeCandidates(receiverType.Get(), doc.URI, cursorPos, state) {
		matches := state.SearchByFQN(fqn)
		if len(matches) > 0 {
			return option.Some(resolveLexicalReceiverAlias(matches[0], state))
		}
	}

	return option.None[symbols.Indexable]()
}

// resolveLexicalReceiverAlias unwraps type aliases recovered by bare-dot
// lexical lookup so completion can use the inspectable target declaration.
//
// Parser-backed access-path search already resolves aliases while traversing
// expressions like `self.days.member`. The lexical recovery path is earlier and
// cheaper, so it must do the same small alias step before building members and
// receiver methods. If the alias points at a primitive or otherwise unindexed
// target, the alias itself is preserved so typedef receiver methods still work.
func resolveLexicalReceiverAlias(indexable symbols.Indexable, state *l.ProjectState) symbols.Indexable {
	definition, ok := indexable.(*symbols.Def)
	if !ok || !definition.ResolvesToType() {
		return indexable
	}

	matches := state.SearchByFQN(definition.ResolvedType().GetFullQualifiedName())
	if len(matches) == 0 {
		return indexable
	}

	return matches[0]
}

// lexicalReceiverTypeCandidates returns FQN candidates for a textual type found
// by lexicalReceiverTypeForBareAccess, ordered from most explicit to most local.
func lexicalReceiverTypeCandidates(typeName string, docId string, cursorPos symbols.Position, state *l.ProjectState) []string {
	candidates := []string{typeName}
	if currentModule := currentModuleAtPosition(docId, cursorPos, state); currentModule.IsSome() {
		module := currentModule.Get()
		modulePath := module.GetModuleString()
		if modulePath != "" {
			candidates = append(candidates, modulePath+"::"+typeName)
		}

		for _, importedModule := range module.Imports {
			if !strings.Contains(typeName, "::") {
				candidates = append(candidates, importedModule+"::"+typeName)
				continue
			}

			importLeaf := importedModule
			if strings.Contains(importLeaf, "::") {
				importLeaf = importLeaf[strings.LastIndex(importLeaf, "::")+2:]
			}
			if strings.HasPrefix(typeName, importLeaf+"::") {
				candidates = append(candidates, importedModule+strings.TrimPrefix(typeName, importLeaf))
			}
		}
	}

	candidates = append(candidates, lexicalReceiverProjectQualifiedCandidates(typeName, state)...)

	return candidates
}

// lexicalReceiverProjectQualifiedCandidates expands a partially-qualified type
// such as `event::Event` against known project modules like `sdl3::event`. This
// is a fallback for incomplete parses where the current module/import range no
// longer contains the cursor, so currentModuleAtPosition cannot recover imports.
func lexicalReceiverProjectQualifiedCandidates(typeName string, state *l.ProjectState) []string {
	candidates := []string{}
	if !strings.Contains(typeName, "::") {
		for _, unitModules := range state.GetAllUnitModules() {
			for _, module := range unitModules.Modules() {
				modulePath := module.GetModuleString()
				if modulePath != "" {
					candidates = append(candidates, modulePath+"::"+typeName)
				}
			}
		}
		return candidates
	}

	firstSeparator := strings.Index(typeName, "::")
	moduleLeaf := typeName[:firstSeparator]
	typeSuffix := typeName[firstSeparator:]
	for _, unitModules := range state.GetAllUnitModules() {
		for _, module := range unitModules.Modules() {
			modulePath := module.GetModuleString()
			if modulePath == moduleLeaf || strings.HasSuffix(modulePath, "::"+moduleLeaf) {
				candidates = append(candidates, modulePath+typeSuffix)
			}
		}
	}

	return candidates
}
