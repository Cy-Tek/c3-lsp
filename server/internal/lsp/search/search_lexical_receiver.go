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
	if receiverType := lexicalMethodReceiverTypeForBareAccess(beforeCursor, receiver); receiverType.IsSome() {
		return receiverType
	}

	declarationPattern := lexicalDeclarationPattern(receiver)
	matches := declarationPattern.FindAllStringSubmatch(beforeCursor, -1)
	if len(matches) == 0 {
		return option.None[string]()
	}

	for i := len(matches) - 1; i >= 0; i-- {
		typeExpr := strings.TrimSpace(matches[i][1])
		if lexicalTypeExpressionIsDeclarationType(typeExpr) {
			return option.Some(typeExpr)
		}
	}

	return option.None[string]()
}

// lexicalLocalVariableDeclarationForBareIdentifier returns the nearest obvious
// local declaration for identifier in the textual function containing cursorPos.
//
// It exists for hover/definition recovery when a broken statement causes the
// parsed current function to disappear or an earlier sibling range to overrun
// the cursor. The scanner is intentionally limited to declarations before the
// cursor in the current textual function so same-name locals from earlier
// methods cannot leak in.
func (s *Search) lexicalLocalVariableDeclarationForBareIdentifier(
	doc *document.Document,
	cursorPos symbols.Position,
	state *l.ProjectState,
	identifier string,
) option.Option[*symbols.Variable] {
	if identifier == "" {
		return option.None[*symbols.Variable]()
	}

	source := doc.SourceCode.Text
	cursorOffset := cursorPos.IndexIn(source)
	if cursorOffset <= 0 || cursorOffset > len(source) {
		return option.None[*symbols.Variable]()
	}

	functionStart := 0
	if functionRange, ok := textualContainingFunctionRange(doc, cursorPos); ok {
		if startOffset := functionRange.Start.IndexIn(source); startOffset >= 0 && startOffset < cursorOffset {
			functionStart = startOffset
		}
	}

	beforeCursor := source[functionStart:cursorOffset]
	matches := lexicalDeclarationPattern(identifier).FindAllStringSubmatchIndex(beforeCursor, -1)
	if len(matches) == 0 {
		return option.None[*symbols.Variable]()
	}

	var match []int
	typeExpr := ""
	for i := len(matches) - 1; i >= 0; i-- {
		candidate := matches[i]
		if len(candidate) < 6 || candidate[2] < 0 || candidate[3] < 0 || candidate[4] < 0 || candidate[5] < 0 {
			continue
		}
		candidateType := strings.TrimSpace(beforeCursor[candidate[2]:candidate[3]])
		if !lexicalTypeExpressionIsDeclarationType(candidateType) {
			continue
		}
		match = candidate
		typeExpr = candidateType
		break
	}
	if len(match) == 0 {
		return option.None[*symbols.Variable]()
	}

	variableType := lexicalTypeFromExpression(typeExpr)
	if variableType.IsNone() {
		return option.None[*symbols.Variable]()
	}

	idStart := functionStart + match[4]
	idEnd := functionStart + match[5]
	declStart := functionStart + match[0]
	declEnd := functionStart + match[1]
	idRange := symbols.Range{
		Start: doc.SourceCode.OffsetToPosition(idStart),
		End:   doc.SourceCode.OffsetToPosition(idEnd),
	}
	docRange := symbols.Range{
		Start: doc.SourceCode.OffsetToPosition(declStart),
		End:   doc.SourceCode.OffsetToPosition(declEnd),
	}

	moduleName := ""
	if currentModule := currentModuleAtPosition(doc.URI, cursorPos, state); currentModule.IsSome() {
		moduleName = currentModule.Get().GetName()
	}

	variable := symbols.NewVariable(identifier, variableType.Get(), moduleName, doc.URI, idRange, docRange)
	return option.Some(&variable)
}

// lexicalLocalVariableDeclarationsForPrefix returns textual local declarations
// whose names match prefix and are visible before cursorPos in the current
// function.
//
// It complements lexicalLocalVariableDeclarationForBareIdentifier for
// completion lists. Parser-backed scope lookup can miss call-like callback
// binders such as `map.@each(; typeid id, Value value)`, while users still
// expect `val` to complete the visible `value` parameter. Keeping this scanner
// bounded to the current textual function prevents same-name locals from
// earlier sibling functions leaking into completion.
func (s *Search) lexicalLocalVariableDeclarationsForPrefix(
	doc *document.Document,
	cursorPos symbols.Position,
	state *l.ProjectState,
	prefix string,
) []*symbols.Variable {
	source := doc.SourceCode.Text
	cursorOffset := cursorPos.IndexIn(source)
	if cursorOffset <= 0 || cursorOffset > len(source) {
		return nil
	}

	functionStart := 0
	if functionRange, ok := textualContainingFunctionRange(doc, cursorPos); ok {
		if startOffset := functionRange.Start.IndexIn(source); startOffset >= 0 && startOffset < cursorOffset {
			functionStart = startOffset
		}
	}

	beforeCursor := source[functionStart:cursorOffset]
	matches := lexicalAnyDeclarationPattern().FindAllStringSubmatchIndex(beforeCursor, -1)
	if len(matches) == 0 {
		return nil
	}

	moduleName := ""
	if currentModule := currentModuleAtPosition(doc.URI, cursorPos, state); currentModule.IsSome() {
		moduleName = currentModule.Get().GetName()
	}

	var variables []*symbols.Variable
	seen := make(map[string]bool)
	for _, match := range matches {
		if len(match) < 6 || match[2] < 0 || match[3] < 0 || match[4] < 0 || match[5] < 0 {
			continue
		}

		typeExpr := strings.TrimSpace(beforeCursor[match[2]:match[3]])
		if !lexicalTypeExpressionIsDeclarationType(typeExpr) {
			continue
		}

		name := beforeCursor[match[4]:match[5]]
		if !strings.HasPrefix(name, prefix) || seen[name] {
			continue
		}

		variableType := lexicalTypeFromExpression(typeExpr)
		if variableType.IsNone() {
			continue
		}

		idStart := functionStart + match[4]
		idEnd := functionStart + match[5]
		declStart := functionStart + match[0]
		declEnd := functionStart + match[1]
		idRange := symbols.Range{
			Start: doc.SourceCode.OffsetToPosition(idStart),
			End:   doc.SourceCode.OffsetToPosition(idEnd),
		}
		docRange := symbols.Range{
			Start: doc.SourceCode.OffsetToPosition(declStart),
			End:   doc.SourceCode.OffsetToPosition(declEnd),
		}

		variable := symbols.NewVariable(name, variableType.Get(), moduleName, doc.URI, idRange, docRange)
		variables = append(variables, &variable)
		seen[name] = true
	}

	return variables
}

func lexicalDeclarationPattern(identifier string) *regexp.Regexp {
	return regexp.MustCompile(`(?m)([A-Za-z_$][A-Za-z0-9_$]*(?:::[A-Za-z_$][A-Za-z0-9_$]*)?(?:\s*\{[^;\n]*\})?(?:\s*[\*\?])*)\s+(` + regexp.QuoteMeta(identifier) + `)\s*(?:[=;,)])`)
}

func lexicalAnyDeclarationPattern() *regexp.Regexp {
	return regexp.MustCompile(`(?m)([A-Za-z_$][A-Za-z0-9_$]*(?:::[A-Za-z_$][A-Za-z0-9_$]*)?(?:\s*\{[^;\n]*\})?(?:\s*[\*\?])*)\s+([@$#]?[A-Za-z_$][A-Za-z0-9_$]*)\s*(?:[=;,)])`)
}

func lexicalTypeExpressionIsDeclarationType(typeExpr string) bool {
	typeName, ok := firstTypeName(typeExpr)
	if !ok {
		return false
	}

	switch typeName {
	case "catch", "try", "if", "else", "for", "foreach", "while", "switch", "case", "return", "defer",
		"import", "module":
		return false
	default:
		return true
	}
}

// lexicalTypeFromExpression parses the small type-expression subset recognized
// by lexicalReceiverTypeExpressionForBareAccess. It marks declarationless
// primitive receiver types as base-language types so built-in synthetic receiver
// shells can be used when no indexed declaration exists.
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

	baseTypeLanguage := false
	if moduleName == "" {
		_, baseTypeLanguage = primitiveReceiverSurfaceTypes[typeName]
	}

	genericArguments := lexicalGenericArgumentsFromExpression(typeExpr)
	if len(genericArguments) > 0 {
		return option.Some(symbols.NewTypeWithGeneric(baseTypeLanguage, optional, typeName, pointerCount, genericArguments, moduleName))
	}

	if optional {
		return option.Some(symbols.NewOptionalType(baseTypeLanguage, typeName, pointerCount, false, false, option.None[int](), moduleName))
	}

	return option.Some(symbols.NewType(baseTypeLanguage, typeName, pointerCount, false, false, option.None[int](), moduleName))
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
// lexicalMethodReceiverTypeForBareAccess recovers the receiver type of the
// enclosing method when the receiver is used in an incomplete member access.
//
// C3 does not require the receiver to be named `self`, so receiverName is
// matched as the method's first parameter in a shorthand form (`self`, `&self`,
// `g`, `&g`). The match is anchored immediately after the parameter `(` so an
// explicit-typed later parameter that happens to share the name is not mistaken
// for the receiver; those are recovered from their own declaration instead.
func lexicalMethodReceiverTypeForBareAccess(beforeCursor string, receiverName string) option.Option[string] {
	if receiverName == "" {
		return option.None[string]()
	}

	methodPattern := regexp.MustCompile(`(?ms)(?:^|\n)\s*(?:fn|macro)\s+[^{;\n]*?([A-Za-z_$][A-Za-z0-9_$]*(?:::[A-Za-z_$][A-Za-z0-9_$]*)?(?:\s*[\*\?])*)\s*\.\s*[@$#]?[A-Za-z_$][A-Za-z0-9_$]*\s*\(\s*(?:&\s*)?` + regexp.QuoteMeta(receiverName) + `(?:\s*[,)]|$)`)
	matches := methodPattern.FindAllStringSubmatch(beforeCursor, -1)
	if len(matches) == 0 {
		return option.None[string]()
	}

	typeName := strings.TrimSpace(matches[len(matches)-1][1])
	typeName = strings.TrimSpace(strings.TrimRight(typeName, "*?"))
	if typeName == "" {
		return option.None[string]()
	}

	return option.Some(typeName)
}

// lexicalReceiverIndexableForAccess resolves a simple textual receiver type into
// the indexed or synthetic type declaration used by member/method completion.
//
// It is intentionally used only when parser-backed lookup is fragile or has
// failed for an incomplete access expression. That keeps normal completion
// behavior parser-driven while giving `receiver.` and `receiver.prefix`
// completion states a cheap rescue path before returning fallback suggestions.
// Declarationless scalar primitives such as `double` are resolved to synthetic
// shells so imported receiver methods can still be queried.
func (s *Search) lexicalReceiverIndexableForAccess(
	doc *document.Document,
	cursorPos symbols.Position,
	state *l.ProjectState,
	symbolInPosition sourcecode.Word,
) option.Option[symbols.Indexable] {
	if indexable := s.lexicalAccessPathIndexableForAccess(doc, cursorPos, state, symbolInPosition); indexable.IsSome() {
		return indexable
	}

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

	if semanticType := lexicalReceiverSemanticTypeForBareAccess(doc, cursorPos, receiver); semanticType.IsSome() {
		if synthetic := syntheticInspectableTypeFor(semanticType.Get(), doc.URI); synthetic.IsSome() {
			return synthetic
		}
	}

	return option.None[symbols.Indexable]()
}

// lexicalAccessPathIndexableForAccess resolves a parser-fragile access path by
// starting from the first receiver token's textual declaration and then walking
// the already-scanned access-path segments semantically.
//
// This is the recovery path for incomplete chained member completion such as
// `self.items[i].`, where the immediate receiver is the synthetic `[]` segment
// and the ordinary lexical receiver lookup cannot infer a type for that token.
// The function intentionally supports only the same narrow operations used by
// incomplete member completion: struct/bitstruct fields and indexed access.
func (s *Search) lexicalAccessPathIndexableForAccess(
	doc *document.Document,
	cursorPos symbols.Position,
	state *l.ProjectState,
	symbolInPosition sourcecode.Word,
) option.Option[symbols.Indexable] {
	accessPath := symbolInPosition.AccessPath()
	if len(accessPath) == 0 {
		return option.None[symbols.Indexable]()
	}

	receiverType := lexicalReceiverSemanticTypeForBareAccess(doc, cursorPos, accessPath[0].Text())
	if receiverType.IsNone() {
		return option.None[symbols.Indexable]()
	}

	current := s.lexicalTypeDeclaration(receiverType.Get(), doc.URI, cursorPos, state)
	if current.IsNone() {
		return option.None[symbols.Indexable]()
	}

	moduleName := ""
	if currentModule := currentModuleAtPosition(doc.URI, cursorPos, state); currentModule.IsSome() {
		moduleName = currentModule.Get().GetModuleString()
	}

	receiverValue := symbols.NewVariable(
		accessPath[0].Text(),
		receiverType.Get(),
		current.Get().GetModuleString(),
		doc.URI,
		accessPath[0].TextRange(),
		accessPath[0].TextRange(),
	)
	symbolsHierarchy := []symbols.Indexable{&receiverValue, current.Get()}
	indexable := current.Get()

	segments := accessPath[1:]
	for segmentIndex, segment := range segments {
		var next option.Option[symbols.Indexable]
		if segment.Text() == "[]" {
			next = s.indexedAccessElementValue(indexable, segment, doc.URI, state, symbolsHierarchy)
		} else {
			next = s.lexicalMemberIndexable(indexable, segment, doc.URI, moduleName, state, symbolsHierarchy)
		}
		if next.IsNone() {
			return option.None[symbols.Indexable]()
		}

		indexable = next.Get()
		symbolsHierarchy = appendResolutionContext(symbolsHierarchy, indexable)
		if segmentIndex == len(segments)-1 {
			if alias := nativeCollectionAliasForLexicalMember(indexable, state); alias.IsSome() {
				return alias
			}
		}
		if resolved := s.resolveLexicalAccessIndexable(indexable, doc.URI, moduleName, state, symbolsHierarchy); resolved.IsSome() {
			indexable = resolved.Get()
			symbolsHierarchy = appendResolutionContext(symbolsHierarchy, indexable)
		}
	}

	return option.Some(indexable)
}

// nativeCollectionAliasForLexicalMember preserves the alias declaration for the
// final receiver in a lexical access chain when that member's type is an alias
// to a native collection such as `Vec3 = double[<3>]`.
//
// The alias carries receiver methods declared as `Vec3.method`, and its
// resolved native collection shape carries stdlib wildcard methods such as
// `double[<*>].normalize`. Returning the alias at the completion receiver lets
// the normal member-completion path contribute both surfaces.
func nativeCollectionAliasForLexicalMember(indexable symbols.Indexable, state *l.ProjectState) option.Option[symbols.Indexable] {
	member, ok := indexable.(*symbols.StructMember)
	if !ok || member.GetType() == nil {
		return option.None[symbols.Indexable]()
	}

	for _, match := range state.SearchByFQN(member.GetType().GetFullQualifiedName()) {
		definition, ok := match.(*symbols.Def)
		if !ok || !definition.ResolvesToType() {
			continue
		}
		if definition.ResolvedType().IsCollection() {
			return option.Some[symbols.Indexable](definition)
		}
	}

	return option.None[symbols.Indexable]()
}

// lexicalTypeDeclaration finds the indexed declaration for a lexical type while
// preserving the import and project-wide fallback behavior used by the simpler
// lexical receiver path.
func (s *Search) lexicalTypeDeclaration(receiverType symbols.Type, docId string, cursorPos symbols.Position, state *l.ProjectState) option.Option[symbols.Indexable] {
	typeName := receiverType.GetName()
	if typeName == "" {
		return option.None[symbols.Indexable]()
	}
	if receiverType.GetModule() != "" {
		typeName = receiverType.GetModule() + "::" + typeName
	}

	for _, fqn := range lexicalReceiverTypeCandidates(typeName, docId, cursorPos, state) {
		matches := state.SearchByFQN(fqn)
		if len(matches) > 0 {
			return option.Some(resolveLexicalReceiverAlias(matches[0], state))
		}
	}

	if synthetic := syntheticInspectableTypeFor(receiverType, docId); synthetic.IsSome() {
		return synthetic
	}

	return option.None[symbols.Indexable]()
}

// lexicalMemberIndexable resolves one field segment while preserving the member
// in symbolsHierarchy so later generic substitution can still see container
// arguments such as `List{Signature}`.
func (s *Search) lexicalMemberIndexable(
	parent symbols.Indexable,
	segment sourcecode.Word,
	docId string,
	moduleName string,
	state *l.ProjectState,
	symbolsHierarchy []symbols.Indexable,
) option.Option[symbols.Indexable] {
	switch typedParent := parent.(type) {
	case *symbols.Struct:
		for _, member := range typedParent.GetMembers() {
			if member.GetName() != segment.Text() {
				continue
			}
			if member.GetType().IsGenericArgument() {
				member = member.WithType(s.resolveType(*member.GetType(), symbolsHierarchy, state))
			}
			if member.IsStruct() {
				if substruct := member.Substruct(); substruct.IsSome() {
					return option.Some[symbols.Indexable](substruct.Get())
				}
			}

			return option.Some[symbols.Indexable](member)
		}

	case *symbols.Bitstruct:
		for _, member := range typedParent.Members() {
			if member.GetName() == segment.Text() {
				return option.Some[symbols.Indexable](member)
			}
		}
	}

	return option.None[symbols.Indexable]()
}

// resolveLexicalAccessIndexable unwraps variables, aliases, distincts, and
// function return values reached by lexical access recovery until an inspectable
// declaration is found. It mirrors the lightweight type-resolution loop used by
// parser-backed parent lookup without changing member-readability decisions.
func (s *Search) resolveLexicalAccessIndexable(
	indexable symbols.Indexable,
	docId string,
	moduleName string,
	state *l.ProjectState,
	symbolsHierarchy []symbols.Indexable,
) option.Option[symbols.Indexable] {
	for protect := 0; protect < 1000; protect++ {
		if isInspectable(indexable) {
			return option.Some(indexable)
		}

		resolved := s.resolve(indexable, docId, moduleName, state, symbolsHierarchy, sourcecode.Word{}, FindDebugger{})
		if resolved == nil {
			return option.None[symbols.Indexable]()
		}
		indexable = resolved
		symbolsHierarchy = appendResolutionContext(symbolsHierarchy, indexable)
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
