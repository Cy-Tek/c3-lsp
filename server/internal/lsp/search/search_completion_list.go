package search

import (
	"cmp"
	"fmt"
	"slices"
	"strings"

	"github.com/pherrymason/c3-lsp/internal/lsp/context"
	l "github.com/pherrymason/c3-lsp/internal/lsp/project_state"
	protocol_utils "github.com/pherrymason/c3-lsp/internal/lsp/protocol"
	sp "github.com/pherrymason/c3-lsp/internal/lsp/search_params"
	"github.com/pherrymason/c3-lsp/pkg/c3"
	"github.com/pherrymason/c3-lsp/pkg/cast"
	"github.com/pherrymason/c3-lsp/pkg/document"
	"github.com/pherrymason/c3-lsp/pkg/document/sourcecode"
	"github.com/pherrymason/c3-lsp/pkg/option"
	p "github.com/pherrymason/c3-lsp/pkg/parser"
	"github.com/pherrymason/c3-lsp/pkg/symbols"
	"github.com/pherrymason/c3-lsp/pkg/symbols_table"
	"github.com/pherrymason/c3-lsp/pkg/utils"
	protocol "github.com/tliron/glsp/protocol_3_16"
)

func isCompletingAModulePath(doc *document.Document, cursorPosition symbols.Position) (bool, string) {
	if doc.SourceCode.PositionIsPastLastLine(cursorPosition) {
		return false, ""
	}

	// Cursor is just right after last char, let's rewind one place
	position := cursorPosition
	if cursorPosition.Character > 0 {
		position = cursorPosition.RewindCharacter()
	}

	index := position.IndexIn(doc.SourceCode.Text)
	if index >= len(doc.SourceCode.Text) {
		return false, ""
	}

	// Read backwards until a separator character is found.
	startIndex := index
	for i := index; i >= 0; i-- {
		r := rune(doc.SourceCode.Text[i])
		//fmt.Printf("%c\n", r)
		if isModulePathCompletionRune(r) {
			startIndex = i
		} else {
			break
		}
	}
	sentence := doc.SourceCode.Text[startIndex : index+1]
	if !isModulePathCompletionSentence(sentence) {
		return false, ""
	}
	// fmt.Println("sentence: ", sentence)

	containsModulePathSeparator := strings.Contains(sentence, ":")
	containsChainSeparator := strings.Contains(sentence, ".")

	return (!containsModulePathSeparator && !containsChainSeparator) || (containsModulePathSeparator && !containsChainSeparator), sentence
}

// existingModuleSeparatorCompletionSentence returns a module-path sentence when
// completion was triggered on either colon of an existing `::` separator.
//
// Whole-file probes and some clients ask for completion at the separator byte
// already present in the document, not after the second colon. In that shape the
// generic backward scanner sees only `module` or `module:`, which suggests the
// module name instead of its members. This helper normalizes both colon
// positions to `module::` so the regular module-member completion path can run.
func existingModuleSeparatorCompletionSentence(source string, cursorPosition symbols.Position, completionTrigger string) (string, bool) {
	if completionTrigger != ":" {
		return "", false
	}

	cursorIndex := cursorPosition.IndexIn(source)
	if cursorIndex < 0 || cursorIndex > len(source) {
		return "", false
	}

	separatorStart := -1
	if cursorIndex+1 < len(source) && source[cursorIndex] == ':' && source[cursorIndex+1] == ':' {
		separatorStart = cursorIndex
	} else if cursorIndex > 0 && cursorIndex < len(source) && source[cursorIndex-1] == ':' && source[cursorIndex] == ':' {
		separatorStart = cursorIndex - 1
	}
	if separatorStart == -1 {
		return "", false
	}

	start := separatorStart
	for start > 0 {
		r := rune(source[start-1])
		if isModulePathPrefixRune(r) {
			start--
			continue
		}
		break
	}

	sentence := source[start:separatorStart] + "::"
	if !isModulePathCompletionSentence(sentence) || !strings.Contains(sentence, "::") {
		return "", false
	}

	return sentence, true
}

// isModulePathCompletionSentence reports whether sentence contains only C3
// identifier/module-path characters. The raw backward scanner starts on the
// previous byte, so punctuation such as "(" or "," can otherwise become a fake
// module-path prefix and filter all normal scope completions out.
func isModulePathCompletionSentence(sentence string) bool {
	if sentence == "" {
		return false
	}

	for _, r := range sentence {
		if isModulePathCompletionRune(r) {
			continue
		}
		return false
	}

	return true
}

// isModulePathCompletionRune reports whether r can appear in a token-like
// completion sentence that may contain a module path or compile-time type value.
func isModulePathCompletionRune(r rune) bool {
	return isModulePathPrefixRune(r) || r == '.'
}

// isModulePathPrefixRune reports whether r can appear before or inside a
// `::`-scoped completion prefix.
//
// C3 macro type values can be named with `$`, as in `$Type::`, so the scanner
// must preserve that marker when it builds the reflection lookup text.
func isModulePathPrefixRune(r rune) bool {
	return utils.IsAZ09_(r) || r == ':' || r == '$'
}

// previousAccessPath returns the receiver token immediately before word when
// the source scanner was able to build an access path. Completion often runs on
// syntactically incomplete expressions, including bare dots before or after
// existing member text, so callers must treat the receiver as optional instead
// of calling Word.PrevAccessPath directly.
func previousAccessPath(word sourcecode.Word) option.Option[sourcecode.Word] {
	if !word.HasAccessPath() {
		return option.None[sourcecode.Word]()
	}

	return option.Some(word.PrevAccessPath())
}

// parentCompletionSearchParams builds the receiver lookup used for member
// completion. Indexed access is represented by a synthetic `[]` segment, so it
// cannot be recovered by rewinding the physical cursor position into the source
// text; instead the caller-provided access path is trimmed to make `[]` the
// searched symbol.
func parentCompletionSearchParams(doc *document.Document, docParsedModules symbols_table.UnitModules, word sourcecode.Word, receiver sourcecode.Word) sp.SearchParams {
	if receiver.Text() == "[]" {
		accessPath := word.AccessPath()
		if len(accessPath) == 0 {
			return sp.BuildSearchByResolvedWord(doc, docParsedModules, receiver, word.TextRange().End)
		}

		parentWord := sourcecode.NewWordBuilder(receiver.Text(), receiver.TextRange()).
			WithAccessPath(accessPath[:len(accessPath)-1]).
			Build()
		return sp.BuildSearchByResolvedWord(doc, docParsedModules, parentWord, word.TextRange().End)
	}

	// A receiver carrying call-site generic arguments, such as
	// `getSystem{RenderSystem}(r)`, must be searched through the already-scanned
	// word: re-scanning from the receiver's cursor position cannot see the
	// `{...}` arguments, which sit to the right of that position.
	if len(receiver.GenericArguments()) > 0 {
		return sp.BuildSearchByResolvedWord(doc, docParsedModules, receiver, word.TextRange().End)
	}

	return sp.BuildSearchBySymbolUnderCursor(doc, docParsedModules, receiver.TextRange().End.RewindCharacter())
}

// importCompletionContext captures a completion request located in the module
// target portion of an import declaration. Import targets are not ordinary
// in-scope symbols: they must discover modules before those modules are
// imported, and they must not offer functions, types, locals, or keywords.
type importCompletionContext struct {
	isImport  bool
	target    string
	editRange protocol.Range
}

// importCompletionContextAtCursor detects a simple import target by reading the
// current physical line up to cursorPosition. The parser may not have a usable
// module range while the import declaration is incomplete, so this intentionally
// uses raw source text and accepts only the module-path characters valid before
// an import semicolon or attribute list.
func importCompletionContextAtCursor(doc *document.Document, cursorPosition symbols.Position) importCompletionContext {
	if doc.SourceCode.PositionIsPastLastLine(cursorPosition) {
		return importCompletionContext{}
	}

	cursorIndex := cursorPosition.IndexIn(doc.SourceCode.Text)
	if cursorIndex < 0 {
		return importCompletionContext{}
	}
	if cursorIndex > len(doc.SourceCode.Text) {
		cursorIndex = len(doc.SourceCode.Text)
	}

	lineStartIndex := strings.LastIndex(doc.SourceCode.Text[:cursorIndex], "\n") + 1
	lineEndOffset := strings.Index(doc.SourceCode.Text[cursorIndex:], "\n")
	lineEndIndex := len(doc.SourceCode.Text)
	if lineEndOffset >= 0 {
		lineEndIndex = cursorIndex + lineEndOffset
	}
	linePrefix := doc.SourceCode.Text[lineStartIndex:cursorIndex]
	trimmedPrefix := strings.TrimLeft(linePrefix, " \t")
	leadingIndent := len(linePrefix) - len(trimmedPrefix)

	if !strings.HasPrefix(trimmedPrefix, "import") {
		return importCompletionContext{}
	}

	afterKeyword := strings.TrimPrefix(trimmedPrefix, "import")
	if afterKeyword == "" {
		return importCompletionContext{}
	}
	if afterKeyword[0] != ' ' && afterKeyword[0] != '\t' {
		return importCompletionContext{}
	}

	targetStartInTrimmed := len("import")
	for targetStartInTrimmed < len(trimmedPrefix) && (trimmedPrefix[targetStartInTrimmed] == ' ' || trimmedPrefix[targetStartInTrimmed] == '\t') {
		targetStartInTrimmed++
	}

	target := trimmedPrefix[targetStartInTrimmed:]
	if !isImportCompletionTargetPrefix(target) {
		return importCompletionContext{}
	}

	targetStartCharacter := uint(leadingIndent + targetStartInTrimmed)
	editStartCharacter := targetStartCharacter
	editEndCharacter := uint(cursorPosition.Character)
	targetSuffix := importTargetSuffix(doc.SourceCode.Text[cursorIndex:lineEndIndex])
	editEndCharacter += uint(len(targetSuffix))
	if moduleContext := modulePathCompletionContextFromSentence(target); moduleContext.modulePath.IsSome() {
		segmentStartInTarget := strings.LastIndex(target, "::") + len("::")
		editStartCharacter = targetStartCharacter + uint(segmentStartInTarget)
		editEndCharacter = editStartCharacter + uint(len(moduleContext.prefix)+len(targetSuffix))
	}

	return importCompletionContext{
		isImport: true,
		target:   target,
		editRange: protocol_utils.NewLSPRange(
			uint32(cursorPosition.Line),
			uint32(editStartCharacter),
			uint32(cursorPosition.Line),
			uint32(editEndCharacter),
		),
	}
}

func importTargetSuffix(lineSuffix string) string {
	for index, r := range lineSuffix {
		if utils.IsAZ09_(r) || r == ':' {
			continue
		}
		return lineSuffix[:index]
	}

	return lineSuffix
}

// isImportCompletionTargetPrefix reports whether target is still the module path
// prefix part of an import declaration. Once the line contains whitespace,
// attributes, or a semicolon after the target, completion should fall back to
// normal behavior instead of rewriting non-target text.
func isImportCompletionTargetPrefix(target string) bool {
	for _, r := range target {
		if utils.IsAZ09_(r) || r == ':' {
			continue
		}
		return false
	}
	return true
}

// shouldSuppressCompletionAtCursor reports whether completion should return no
// items before attempting any symbol lookup.
//
// This is intentionally narrower than completionSymbolInPosition's punctuation
// normalization. Parentheses and commas can still be meaningful expression
// completion sites, while comments, strings, statement terminators, and suffix
// operators are places where global keyword fallback creates noise instead of
// useful suggestions.
func shouldSuppressCompletionAtCursor(source string, cursorPosition symbols.Position) bool {
	cursorIndex := cursorPosition.IndexIn(source)
	if cursorIndex < 0 {
		return true
	}
	if cursorIndex > len(source) {
		cursorIndex = len(source)
	}

	if cursorIsInsideNonCode(source, cursorIndex) {
		return true
	}

	return cursorFollowsNonSemanticCompletionPunctuation(source, cursorIndex)
}

// cursorIsInsideNonCode scans the source up to cursorIndex and reports whether
// the cursor is inside a line comment, block comment, raw string, quoted string,
// or character literal. Completion handlers use this lexical guard because the
// parser can lose literal/comment node context while the user is editing
// incomplete code.
func cursorIsInsideNonCode(source string, cursorIndex int) bool {
	if cursorStartsOrTouchesComment(source, cursorIndex) || cursorTouchesLiteralDelimiter(source, cursorIndex) {
		return true
	}

	inLineComment := false
	inBlockComment := false
	inString := false
	inRawString := false
	inChar := false
	escaped := false

	for i := 0; i < cursorIndex; i++ {
		ch := source[i]
		next := byte(0)
		if i+1 < cursorIndex {
			next = source[i+1]
		}

		if inLineComment {
			if ch == '\n' {
				inLineComment = false
			}
			continue
		}
		if inBlockComment {
			if (ch == '*' && next == '/') || (ch == '*' && next == '>') {
				inBlockComment = false
				i++
			}
			continue
		}
		if inRawString {
			if ch == '`' {
				inRawString = false
			}
			continue
		}
		if inString {
			if escaped {
				escaped = false
				continue
			}
			if ch == '\\' {
				escaped = true
				continue
			}
			if ch == '"' {
				inString = false
			}
			continue
		}
		if inChar {
			if escaped {
				escaped = false
				continue
			}
			if ch == '\\' {
				escaped = true
				continue
			}
			if ch == '\'' {
				inChar = false
			}
			continue
		}

		switch {
		case ch == '/' && next == '/':
			inLineComment = true
			i++
		case ch == '/' && next == '*':
			inBlockComment = true
			i++
		case ch == '<' && next == '*':
			inBlockComment = true
			i++
		case ch == '`':
			inRawString = true
		case ch == '"':
			inString = true
		case ch == '\'':
			inChar = true
		}
	}

	return inLineComment || inBlockComment || inRawString || inString || inChar
}

// cursorStartsOrTouchesComment handles completion requests at the comment
// delimiter itself. The main lexical scan only sees bytes strictly before the
// cursor, so a request on either slash of `//` or either byte of `/*` would
// otherwise look like ordinary punctuation and fall through to global fallback.
func cursorStartsOrTouchesComment(source string, cursorIndex int) bool {
	if cursorIndex < 0 || cursorIndex > len(source) {
		return false
	}
	if cursorIndex+1 < len(source) && source[cursorIndex] == '/' && (source[cursorIndex+1] == '/' || source[cursorIndex+1] == '*') {
		return true
	}
	if cursorIndex+1 < len(source) && source[cursorIndex] == '<' && source[cursorIndex+1] == '*' {
		return true
	}
	if cursorIndex+1 < len(source) && source[cursorIndex] == '*' && source[cursorIndex+1] == '>' {
		return true
	}
	if cursorIndex > 0 && cursorIndex < len(source) && source[cursorIndex-1] == '/' && (source[cursorIndex] == '/' || source[cursorIndex] == '*') {
		return true
	}
	if cursorIndex > 0 && cursorIndex < len(source) && source[cursorIndex-1] == '<' && source[cursorIndex] == '*' {
		return true
	}
	if cursorIndex > 0 && cursorIndex < len(source) && source[cursorIndex-1] == '*' && source[cursorIndex] == '>' {
		return true
	}

	return false
}

// cursorTouchesLiteralDelimiter treats completion on a string, raw string, or
// character delimiter as a literal context. This closes the same boundary gap
// as comment delimiter detection for clients that request completion before
// the cursor has advanced into the literal body.
func cursorTouchesLiteralDelimiter(source string, cursorIndex int) bool {
	if cursorIndex < 0 || cursorIndex >= len(source) {
		return false
	}

	switch source[cursorIndex] {
	case '`', '"', '\'':
		return true
	default:
		return false
	}
}

// cursorFollowsNonSemanticCompletionPunctuation identifies cursor positions on
// or just after punctuation that terminates or decorates an expression without
// opening a useful completion context. It deliberately allows `.`, `:`, `@`,
// `$`, commas, and parentheses because those are valid triggers for member,
// module, attribute, macro, or expression completions elsewhere in this file.
func cursorFollowsNonSemanticCompletionPunctuation(source string, cursorIndex int) bool {
	if cursorIndex < 0 {
		return false
	}
	if cursorIndex < len(source) && isNonSemanticCompletionPunctuation(source[cursorIndex]) {
		return cursorAtNonSemanticCompletionPunctuation(source, cursorIndex)
	}
	if cursorIndex <= 0 {
		return false
	}

	return isNonSemanticCompletionPunctuation(source[cursorIndex-1])
}

// isNonSemanticCompletionPunctuation reports whether ch is a token where
// completion fallback should stay silent rather than offering globals.
func isNonSemanticCompletionPunctuation(ch byte) bool {
	return ch == ';' || ch == '!'
}

// cursorAtNonSemanticCompletionPunctuation decides whether a completion request
// positioned before a terminator/operator is really on the punctuation token.
// Prefix completions such as `Ab|||;` and member completions such as `c.|||;`
// still need to work, while literal or expression-end positions such as
// `1|||;` and `maybe()|||!` should stay silent.
func cursorAtNonSemanticCompletionPunctuation(source string, cursorIndex int) bool {
	if cursorIndex <= 0 {
		return true
	}

	prev := source[cursorIndex-1]
	return !isCompletionPrefixBoundary(prev)
}

// isCompletionPrefixBoundary reports whether a byte immediately before a
// punctuation token can still be part of a meaningful completion prefix.
func isCompletionPrefixBoundary(ch byte) bool {
	return (ch >= 'a' && ch <= 'z') || (ch >= 'A' && ch <= 'Z') || ch == '_' || ch == '$' || ch == '@' || ch == '.' || ch == ':'
}

// recoverDotTriggerAccessPath builds a synthetic chain context when the completion
// request was triggered by "." and the client reports the cursor before the dot
// is inserted in the document text.
//
// This occurs in editors that request completion on trigger characters before
// applying the character itself. Without this fallback, presses on "." can look
// like ordinary scope completion even when the intent is to access members or
// methods.
func recoverDotTriggerAccessPath(
	symbolInPosition sourcecode.Word,
	completionTrigger string,
) sourcecode.Word {
	if completionTrigger != "." || symbolInPosition.IsSeparator() || symbolInPosition.Text() == "" {
		return symbolInPosition
	}

	end := symbolInPosition.TextRange().End
	dotRange := symbols.NewRange(
		end.Line,
		end.Character,
		end.Line,
		end.Character,
	)

	return sourcecode.NewWordBuilder(".", dotRange).WithAccessPath(symbolInPosition.GetFullAccessPath()).Build()
}

// completionSymbolInPosition returns the symbol prefix used for completion.
// A cursor on a whitespace-only line should complete with an empty prefix inside
// the current scope; falling back to SourceCode.SymbolInPosition there would
// scan backward to a token on a previous line, such as the ")" in a method
// signature, and filter every scope item out.
func completionSymbolInPosition(doc *document.Document, cursorPosition symbols.Position, docModules *symbols_table.UnitModules) sourcecode.Word {
	if doc.SourceCode.PositionIsPastLastLine(cursorPosition) {
		return emptyCompletionWord(cursorPosition)
	}

	cursorIndex := cursorPosition.IndexIn(doc.SourceCode.Text)
	if cursorIndex < 0 {
		return emptyCompletionWord(cursorPosition)
	}
	if cursorIndex > len(doc.SourceCode.Text) {
		cursorIndex = len(doc.SourceCode.Text)
	}

	lineStartIndex := strings.LastIndex(doc.SourceCode.Text[:cursorIndex], "\n") + 1
	if strings.Trim(doc.SourceCode.Text[lineStartIndex:cursorIndex], " \t\r") == "" {
		return emptyCompletionWord(cursorPosition)
	}
	if linePrefixEndsWithCompletionPunctuation(doc.SourceCode.Text[lineStartIndex:cursorIndex]) {
		return emptyCompletionWord(cursorPosition)
	}

	symbolInPosition := doc.SourceCode.SymbolInPosition(
		cursorPosition.RewindCharacter(),
		docModules,
	)
	if symbolInPosition.Text() != "" && !symbolInPosition.HasAccessPath() && !isCompletionFilterText(symbolInPosition.Text()) {
		return emptyCompletionWord(cursorPosition)
	}

	return symbolInPosition
}

// emptyCompletionWord builds an empty prefix at cursorPosition. Completion uses
// it when the byte before the cursor is punctuation, such as an incomplete
// parameter list's "(" or ",".
func emptyCompletionWord(cursorPosition symbols.Position) sourcecode.Word {
	return sourcecode.NewWordBuilder("", symbols.NewRange(cursorPosition.Line, cursorPosition.Character, cursorPosition.Line, cursorPosition.Character)).Build()
}

// isCompletionFilterText reports whether text can be used as a completion
// prefix. It accepts both ordinary identifiers and explicit module paths so
// `io::` stays on the module-member completion path, while punctuation from
// incomplete declarations such as `(` and `,` is normalized to an empty prefix.
func isCompletionFilterText(text string) bool {
	return isModulePathCompletionSentence(text)
}

// linePrefixEndsWithCompletionPunctuation reports whether the cursor is after
// punctuation that separates declaration or expression elements. SourceCode's
// fallback scan can otherwise skip spaces and reuse an earlier identifier as the
// current prefix, for example `fn void Thing.method(&self, |)` filtering by
// "self" instead of completing with an empty prefix.
func linePrefixEndsWithCompletionPunctuation(linePrefix string) bool {
	for i := len(linePrefix) - 1; i >= 0; i-- {
		switch linePrefix[i] {
		case ' ', '\t', '\r':
			continue
		case '.', ':':
			return false
		default:
			return !utils.IsAZ09_(rune(linePrefix[i]))
		}
	}

	return false
}

// Checks if writing seems to be a chain of components (example: aStruct.aMember)
// If that's the case, it will return the position of the last character of previous token
func isCompletingAChain(doc *document.Document, cursorPosition symbols.Position) (bool, symbols.Position) {
	if doc.SourceCode.PositionIsPastLastLine(cursorPosition) {
		return false, symbols.Position{}
	}

	// Cursor is just right after last char, let's rewind one place
	position := cursorPosition
	if cursorPosition.Character > 0 {
		position = cursorPosition.RewindCharacter()
	}

	index := position.IndexIn(doc.SourceCode.Text)
	if index >= len(doc.SourceCode.Text) {
		return false, symbols.Position{}
	}

	// Read backwards until a separator character is found.
	startIndex := index
	for i := index; i >= 0; i-- {
		r := rune(doc.SourceCode.Text[i])
		//fmt.Printf("%c\n", r)
		if utils.IsAZ09_(r) || r == '.' || r == ':' {
			startIndex = i
		} else {
			break
		}
	}
	sentence := doc.SourceCode.Text[startIndex : index+1]
	//fmt.Println("sentence: ", sentence)
	var previousPosition symbols.Position

	containsSeparator := strings.Contains(sentence, ".") || strings.Contains(sentence, ":")
	if containsSeparator {
		lastIndex := len(sentence) - 1
		if strings.Contains(sentence, ".") {
			lastIndex = strings.LastIndex(sentence, ".")
		} else if strings.Contains(sentence, "::") {
			lastIndex = strings.LastIndex(sentence, "::")
		}
		sub := len(sentence) - lastIndex
		previousPosition = symbols.NewPosition(
			position.Line,
			cursorPosition.Character-uint(sub)-1, // one extra -1 to stay just behind last character
		)
	}

	return containsSeparator, previousPosition
}

// modulePathCompletionContext captures the explicitly typed module path and the
// member prefix after the final `::`. Completion currently gets its prefix from
// SourceCode.SymbolInPosition, but keeping both pieces together makes the
// module-path parsing rule explicit and reusable.
type modulePathCompletionContext struct {
	modulePath option.Option[symbols.ModulePath]
	prefix     string
}

// modulePathCompletionContextFromSentence parses the raw token-like sentence
// immediately before the cursor into the module path before the final `::` and
// the member prefix after it. The final separator is the only one that defines
// the member boundary, so `std::io::epr` scopes to `std::io`, not `std`.
func modulePathCompletionContextFromSentence(possibleModulePath string) modulePathCompletionContext {
	lastModuleSeparator := strings.LastIndex(possibleModulePath, "::")
	if lastModuleSeparator == -1 {
		return modulePathCompletionContext{
			modulePath: option.None[symbols.ModulePath](),
			prefix:     possibleModulePath,
		}
	}

	return modulePathCompletionContext{
		modulePath: option.Some(symbols.NewModulePathFromString(possibleModulePath[:lastModuleSeparator])),
		prefix:     possibleModulePath[lastModuleSeparator+2:],
	}
}

func extractExplicitModulePath(possibleModulePath string) option.Option[symbols.ModulePath] {
	return modulePathCompletionContextFromSentence(possibleModulePath).modulePath
}

// Obtains a doc comment's representation as markup, or nil.
// Only the body is included (not contracts) for brevity.
// Returns: nil | MarkupContent
func GetCompletableDocComment(s symbols.Indexable) any {
	docComment := s.GetDocComment()
	if docComment == nil || docComment.GetBody() == "" {
		return nil
	} else {
		return protocol.MarkupContent{
			Kind:  protocol.MarkupKindMarkdown,
			Value: docComment.GetBody(),
		}
	}
}

func GetCompletionDetail(s symbols.Indexable) *string {
	detail := s.GetCompletionDetail()
	if detail == "" {
		return nil
	} else {
		return &detail
	}
}

// completionItemForIndexable builds the common LSP completion shape for a
// symbol-backed item. Specialized completion contexts may add a TextEdit after
// construction when the client should replace a range different from its normal
// word boundary.
func completionItemForIndexable(s symbols.Indexable) protocol.CompletionItem {
	kind := s.GetKind()
	return protocol.CompletionItem{
		Label:         s.GetName(),
		Kind:          &kind,
		Documentation: GetCompletableDocComment(s),
		Detail:        GetCompletionDetail(s),
	}
}

// completionItemForExpectedEnumMember builds an enum argument completion item
// with explicit filter and replacement metadata.
//
// The label can be either the bare enumerator name or a qualified
// `Enum.MEMBER` spelling. FilterText remains the bare member name so clients can
// keep qualified labels visible after a user types a natural member prefix such
// as `TR`, while TextEdit controls the exact inserted form.
func completionItemForExpectedEnumMember(enumerator *symbols.Enumerator, label string, editRange protocol.Range) protocol.CompletionItem {
	item := completionItemForIndexable(enumerator)
	item.Label = label
	item.FilterText = cast.ToPtr(label)
	item.TextEdit = protocol.TextEdit{
		NewText: label,
		Range:   editRange,
	}
	return item
}

// buildExpectedEnumArgumentCompletionItems returns only the members of the enum
// required by the function or macro parameter containing the completion cursor.
// Returning a handled result prevents broad scope fallback from mixing same-name
// members from unrelated visible enums.
func buildExpectedEnumArgumentCompletionItems(
	enum *symbols.Enum,
	symbolInPosition sourcecode.Word,
) []protocol.CompletionItem {
	prefix := symbolInPosition.Text()
	editRange := symbolInPosition.TextRange().ToLSP()
	items := []protocol.CompletionItem{}

	for _, enumerator := range enum.GetEnumerators() {
		bareLabel := enumerator.GetName()
		qualifiedLabel := enum.GetName() + "." + bareLabel
		if prefix != "" && !strings.HasPrefix(bareLabel, prefix) && !strings.HasPrefix(qualifiedLabel, prefix) {
			continue
		}

		items = append(items, completionItemForExpectedEnumMember(enumerator, bareLabel, editRange))
		items = append(items, completionItemForExpectedEnumMember(enumerator, qualifiedLabel, editRange))
	}

	return items
}

// completionPrefixStartsWithMacroMarker reports whether the current completion
// token is aiming at a macro-local symbol rather than an enum constant.
func completionPrefixStartsWithMacroMarker(symbolInPosition sourcecode.Word) bool {
	text := symbolInPosition.Text()
	return text != "" && isMacroMarkerByte(text[0])
}

// completionItemForScopedSymbol builds an ordinary in-scope completion item.
// When a prefix is already typed, the explicit edit/filter metadata keeps
// clients with different word-boundary rules, including Helix, aligned with the
// server's prefix calculation.
func completionItemForScopedSymbol(s symbols.Indexable, symbolInPosition sourcecode.Word, filterMembers bool) protocol.CompletionItem {
	item := completionItemForIndexable(s)
	if scopedSymbolNeedsExplicitReplacement(s, symbolInPosition, filterMembers) {
		item.FilterText = cast.ToPtr(s.GetName())
		item.TextEdit = protocol.TextEdit{
			NewText: s.GetName(),
			Range:   symbolInPosition.TextRange().ToLSP(),
		}
	}

	return item
}

// appendMissingLexicalLocalPrefixSymbols adds textual locals recovered from the
// current function without duplicating parser-backed symbols already in scope.
//
// This is intentionally a completion-list supplement rather than a replacement:
// parser symbols still carry richer metadata when they exist, while lexical
// symbols cover callback-style binders that are visible in source but not
// represented as function variables.
func appendMissingLexicalLocalPrefixSymbols(scopeSymbols []symbols.Indexable, lexicalLocals []*symbols.Variable) []symbols.Indexable {
	if len(lexicalLocals) == 0 {
		return scopeSymbols
	}

	seen := make(map[string]bool, len(scopeSymbols))
	for _, symbol := range scopeSymbols {
		seen[completionScopeSymbolKey(symbol)] = true
	}

	for _, local := range lexicalLocals {
		key := completionScopeSymbolKey(local)
		if seen[key] {
			continue
		}

		scopeSymbols = append(scopeSymbols, local)
		seen[key] = true
	}

	return scopeSymbols
}

func completionScopeSymbolKey(symbol symbols.Indexable) string {
	idRange := symbol.GetIdRange()
	return fmt.Sprintf(
		"%s:%s:%d:%d:%d:%d",
		symbol.GetName(),
		symbol.GetDocumentURI(),
		idRange.Start.Line,
		idRange.Start.Character,
		idRange.End.Line,
		idRange.End.Character,
	)
}

// scopedSymbolNeedsExplicitReplacement reports whether a plain in-scope symbol
// needs the same explicit replacement metadata already used by methods and
// module completions. Underscore-bearing variables are the practical Helix
// pain point: without an edit range, the client may filter/replace using a word
// boundary that disagrees with the server's C3 identifier scan. Compile-time
// variables need the same treatment because clients can treat `$` as punctuation
// and insert the selected label after the already-typed `$` instead of replacing
// the whole server-side token.
func scopedSymbolNeedsExplicitReplacement(s symbols.Indexable, symbolInPosition sourcecode.Word, filterMembers bool) bool {
	return filterMembers &&
		symbolInPosition.Text() != "" &&
		s.GetKind() == protocol.CompletionItemKindVariable &&
		(strings.Contains(s.GetName(), "_") ||
			strings.HasPrefix(s.GetName(), "$") ||
			strings.HasPrefix(symbolInPosition.Text(), "$"))
}

// methodCompletionReplacementRange returns the access-member range overwritten
// when inserting a method name. Methods are stored as `Type.method`, but member
// completion should insert only `method` after the receiver separator. For a
// bare separator such as `self.`, there is no typed method prefix to replace, so
// the range must be an empty insertion point immediately after the separator;
// clients such as Zed reject method completions when that range extends past the
// current cursor.
func methodCompletionReplacementRange(symbolToSearch sourcecode.Word) protocol.Range {
	if !symbolToSearch.IsSeparator() {
		return symbolToSearch.TextRange().ToLSP()
	}

	separatorEnd := symbolToSearch.TextRange().End
	return protocol_utils.NewLSPRange(
		uint32(separatorEnd.Line),
		uint32(separatorEnd.Character),
		uint32(separatorEnd.Line),
		uint32(separatorEnd.Character),
	)
}

// completionItemForAccessMember builds a field/member completion for receiver
// access expressions, adding explicit filter and replacement metadata only when
// the user has already typed a member prefix.
//
// Without a TextEdit, clients have to infer the current replacement span from
// their own word-boundary rules. That is fragile after C3 access separators:
// `self.i` should replace only `i`. Plain bare-dot completion keeps its
// historical item shape because the cursor is already at the insertion point
// and some existing clients/tests depend on that simpler response.
func completionItemForAccessMember(s symbols.Indexable, symbolToSearch sourcecode.Word) protocol.CompletionItem {
	item := completionItemForIndexable(s)
	if symbolToSearch.IsSeparator() || symbolToSearch.Text() == "" {
		return item
	}

	name := s.GetName()
	item.FilterText = cast.ToPtr(name)
	item.TextEdit = protocol.TextEdit{
		NewText: name,
		Range:   methodCompletionReplacementRange(symbolToSearch),
	}
	return item
}

// completionItemForMethod builds the shared LSP item shape for method
// completions from either trie-backed or scoped method lookup.
func completionItemForMethod(fn *symbols.Function, replacementRange protocol.Range) protocol.CompletionItem {
	item := completionItemForIndexable(fn)
	item.FilterText = cast.ToPtr(fn.GetMethodName())
	if nativeCollectionReceiverIdentifier(fn.GetTypeIdentifier()) {
		item.SortText = cast.ToPtr("0:" + fn.GetMethodName())
	}
	item.TextEdit = protocol.TextEdit{
		NewText: fn.GetMethodName(),
		Range:   replacementRange,
	}
	return item
}

// nativeCollectionReceiverIdentifier reports whether receiver is a native vector
// or collection method receiver spelling such as `double[<*>]` or `double[<3>]`.
func nativeCollectionReceiverIdentifier(receiver string) bool {
	return strings.Contains(receiver, "[<") && strings.Contains(receiver, ">]")
}

// completionItemForLanguageToken creates a keyword completion item and, for C3
// tokens that begin with non-identifier prefix characters, attaches an explicit
// replacement edit for the full token under the cursor.
//
// Some clients, including Helix, use their own word-boundary rules when a
// completion item has only a label. Those rules may treat '@' and '$' as outside
// the current word, so accepting '@dynamic' after typing '@d' can insert the
// label after the existing '@'. Supplying a TextEdit for @/$-prefixed tokens
// makes the intended replacement range unambiguous without changing ordinary
// identifier keyword completions.
func completionItemForLanguageToken(label string, kind protocol.CompletionItemKind, symbolInPosition sourcecode.Word) protocol.CompletionItem {
	item := protocol.CompletionItem{
		Label: label,
		Kind:  &kind,
	}

	typedToken := symbolInPosition.Text()
	if strings.HasPrefix(typedToken, "@") || strings.HasPrefix(typedToken, "$") || strings.HasPrefix(label, "@") || strings.HasPrefix(label, "$") {
		item.TextEdit = protocol.TextEdit{
			NewText: label,
			Range:   symbolInPosition.TextRange().ToLSP(),
		}
	}

	return item
}

// completionItemForModule builds a module completion that replaces the import
// target or module-path token currently under the cursor with completionLabel.
func completionItemForModule(module symbols.Indexable, completionLabel string, editRange protocol.Range) protocol.CompletionItem {
	return protocol.CompletionItem{
		Label: completionLabel,
		Kind:  cast.ToPtr(module.GetKind()),
		TextEdit: protocol.TextEdit{
			NewText: completionLabel,
			Range:   editRange,
		},
		Documentation: GetCompletableDocComment(module),
		Detail:        GetCompletionDetail(module),
	}
}

// currentModuleAtPosition finds the module declaration that owns position in
// docId. Completion uses this to decide which fully qualified modules may also
// be referenced through a relative module path from the current scope.
func currentModuleAtPosition(docId string, position symbols.Position, state *l.ProjectState) option.Option[*symbols.Module] {
	unitModules := state.GetUnitModulesByDoc(docId)
	if unitModules == nil {
		return option.None[*symbols.Module]()
	}

	for _, module := range unitModules.Modules() {
		if module.GetDocumentRange().HasPosition(position) {
			return option.Some(module)
		}
	}

	if moduleName := unitModules.FindContextModuleInCursorPosition(position); moduleName != "" {
		if module := unitModules.Get(moduleName); module != nil {
			return option.Some(module)
		}
	}

	return option.None[*symbols.Module]()
}

// moduleCompletionLabel returns the shortest name that should be shown for a
// visible module when that short name is what matched the user's typed prefix.
//
// Existing completions that match their fully qualified name keep that label so
// module-path completions such as "app::" continue to insert the qualified
// module path.
func moduleCompletionLabel(module symbols.Indexable, typedPrefix string, currentModule option.Option[*symbols.Module]) string {
	fullName := module.GetName()
	relativeName := relativeModuleName(module, currentModule)

	if typedPrefix != "" && !strings.HasPrefix(fullName, typedPrefix) && strings.HasPrefix(relativeName, typedPrefix) {
		return relativeName
	}

	return fullName
}

// relativeModuleName returns the module path that is directly addressable from
// currentModule, either as a child of the current module or as the leaf name of
// an explicitly imported module.
func relativeModuleName(module symbols.Indexable, currentModule option.Option[*symbols.Module]) string {
	fullName := module.GetName()
	if currentModule.IsNone() {
		return fullName
	}

	current := currentModule.Get()
	currentModulePath := current.GetModuleString()
	if currentModulePath != "" && strings.HasPrefix(fullName, currentModulePath+"::") {
		return strings.TrimPrefix(fullName, currentModulePath+"::")
	}

	for _, importedModule := range current.Imports {
		if importedModule == fullName && strings.Contains(fullName, "::") {
			return fullName[strings.LastIndex(fullName, "::")+2:]
		}
	}

	return fullName
}

// Search for a type's methods.
func (s *Search) BuildMethodCompletions(
	state *l.ProjectState,
	parentTypeFQN string,
	filterMembers bool,
	symbolToSearch sourcecode.Word,
) []protocol.CompletionItem {
	var items []protocol.CompletionItem

	// Search in enum methods
	var methods []symbols.Indexable
	var query string
	if !filterMembers {
		query = parentTypeFQN + "."
	} else {
		query = parentTypeFQN + "." + symbolToSearch.Text() + "*"
	}

	replacementRange := methodCompletionReplacementRange(symbolToSearch)
	methods = state.SearchByFQN(query)
	for _, idx := range methods {
		fn, success := idx.(*symbols.Function)
		if !success {
			s.logger.Warningf("unexpected: query returned non function symbol of type %T, skipping", idx)
			continue
		}
		items = append(items, completionItemForMethod(fn, replacementRange))
	}

	return items
}

// BuildScopedMethodCompletions searches the symbols visible from docId and
// position for extension methods whose receiver type matches parentType.
//
// Method declarations do not have to live in the exact module that declares the
// receiver type. Project modules commonly place an opaque typedef in a parent
// module such as `sdl3` while defining methods for that type in a child module
// such as `sdl3::renderer`. Searching the loadable scope preserves normal
// import/private visibility rules while still allowing parent and child modules
// of the resolved receiver type to contribute methods.
func (s *Search) BuildScopedMethodCompletions(
	state *l.ProjectState,
	parentType symbols.Indexable,
	docId string,
	position symbols.Position,
	filterMembers bool,
	symbolToSearch sourcecode.Word,
) []protocol.CompletionItem {
	lookupContext := newMethodCompletionLookupContext(s, state, docId, position)
	return s.buildScopedMethodCompletionsWithContext(lookupContext, parentType, filterMembers, symbolToSearch)
}

// methodCompletionLookupContext holds method-completion facts that are stable
// within one completion request. Distinct-chain completion can ask for receiver
// methods at several levels; caching visible modules and indexed receiver hits
// avoids recomputing the same scope and trie/index queries for every distinct.
type methodCompletionLookupContext struct {
	// state is the read-only project state queried for receiver-index hits during
	// this completion request. It may be either the real state or an isolated
	// speculative state produced by placeholder recovery.
	state *l.ProjectState

	// visibleModules records the module/private visibility envelope at the cursor
	// so indexed receiver methods can be filtered without materializing every
	// visible symbol from every visible module.
	visibleModules map[string]scopedCompletionModule

	// methodCache memoizes receiver+prefix index queries within a single request,
	// especially for distinct chains that ask for methods on several related
	// receiver types.
	methodCache map[string][]*symbols.Function
}

// newMethodCompletionLookupContext builds the per-request lookup context used by
// member completion. It materializes only module visibility metadata, not all
// visible symbols, so receiver-method completion can stay indexed and cheap.
func newMethodCompletionLookupContext(search *Search, state *l.ProjectState, docId string, position symbols.Position) *methodCompletionLookupContext {
	visibleModules := make(map[string]scopedCompletionModule)
	for _, scopedModule := range search.findModulesInCompletionScope(FindSymbolsParams{
		docId:              docId,
		scopedToModulePath: option.None[symbols.ModulePath](),
		position:           option.Some(position),
	}, state) {
		if scopedModule.moduleOnly {
			continue
		}
		visibleModules[scopedModule.module.GetModuleString()] = scopedModule
	}

	return &methodCompletionLookupContext{
		state:          state,
		visibleModules: visibleModules,
		methodCache:    make(map[string][]*symbols.Function),
	}
}

// receiverMethods returns indexed receiver methods for receiver and prefix,
// memoized for the lifetime of the completion request.
func (ctx *methodCompletionLookupContext) receiverMethods(receiver string, prefix string) []*symbols.Function {
	cacheKey := receiver + "\x00" + prefix
	if methods, ok := ctx.methodCache[cacheKey]; ok {
		return methods
	}

	methods := ctx.state.SearchReceiverMethods(receiver, prefix)
	ctx.methodCache[cacheKey] = methods
	return methods
}

// buildScopedMethodCompletionsWithContext converts indexed receiver methods
// into LSP completion items after applying the visible-module, private-symbol,
// and receiver-relationship checks for the current completion request.
func (s *Search) buildScopedMethodCompletionsWithContext(
	lookupContext *methodCompletionLookupContext,
	parentType symbols.Indexable,
	filterMembers bool,
	symbolToSearch sourcecode.Word,
) []protocol.CompletionItem {
	var items []protocol.CompletionItem
	seen := make(map[string]bool)
	seenLabels := make(map[string]bool)

	replacementRange := methodCompletionReplacementRange(symbolToSearch)
	prefix := ""
	if filterMembers {
		prefix = symbolToSearch.Text()
	}

	for _, receiver := range methodReceiverQueryNames(parentType) {
		for _, fn := range lookupContext.receiverMethods(receiver, prefix) {
			if seen[fn.GetFQN()] || seenLabels[fn.GetName()] {
				continue
			}

			scopedModule, ok := lookupContext.visibleModules[fn.GetModuleString()]
			if !methodReceiverMatchesType(fn, parentType) {
				continue
			}
			if !ok {
				// Bare-dot recovery can resolve a receiver type even when the
				// incomplete expression collapses the parsed import/module range used
				// for visibleModules. If the method is a public receiver method for the
				// already-resolved type, keep it rather than returning no completion.
				if fn.IsPrivate() || fn.IsLocal() {
					continue
				}
			} else if !visibleDeclaration(fn, scopedModule.currentModule) {
				continue
			}

			seen[fn.GetFQN()] = true
			seenLabels[fn.GetName()] = true
			items = append(items, completionItemForMethod(fn, replacementRange))
		}
	}

	return items
}

// methodReceiverQueryNames returns the receiver identifiers worth querying from
// ProjectState's receiver-method index for parentType. Methods may be declared
// with either a leaf receiver name (`Thing.method`) or a qualified receiver name
// (`app::Thing.method`), so completion queries both forms when they differ.
func methodReceiverQueryNames(parentType symbols.Indexable) []string {
	names := []string{parentType.GetName()}
	if fqn := parentType.GetFQN(); fqn != "" && fqn != parentType.GetName() {
		names = append(names, fqn)
	}
	if def, ok := parentType.(*symbols.Def); ok && def.ResolvesToType() {
		names = append(names, nativeCollectionReceiverQueryNames(*def.ResolvedType())...)
	}
	return slices.Compact(names)
}

// methodReceiverMatchesType reports whether fn is an extension method for
// parentType in a module that can reasonably extend that type.
//
// The receiver identifier is stored as source text, so the primary match is the
// receiver type's leaf name. The module check then prevents unrelated imported
// modules that happen to define the same receiver name from leaking methods into
// completions, while still allowing methods in parent/child modules of the
// receiver's declaration module.
func methodReceiverMatchesType(fn *symbols.Function, parentType symbols.Indexable) bool {
	typeIdentifier := fn.GetTypeIdentifier()
	if typeIdentifier == parentType.GetName() || typeIdentifier == parentType.GetFQN() {
		return methodReceiverModuleMatchesType(fn, parentType)
	}

	if def, ok := parentType.(*symbols.Def); ok && def.ResolvesToType() && nativeCollectionReceiverMatches(typeIdentifier, *def.ResolvedType()) {
		return true
	}

	return false
}

// methodReceiverModuleMatchesType reports whether a receiver method declared on
// the same logical type name belongs to a module family allowed to extend that
// type. Built-in native collection receivers are handled before this check
// because their declaration modules, such as `std::math`, are governed by normal
// visibility/import checks in the caller.
func methodReceiverModuleMatchesType(fn *symbols.Function, parentType symbols.Indexable) bool {
	parentModule := parentType.GetModule()
	if parentModule.IsEmpty() {
		return true
	}

	functionModule := symbols.NewModulePathFromString(fn.GetModuleString())
	return functionModule.IsImplicitlyImported(parentModule)
}

// nativeCollectionReceiverQueryNames returns the receiver spellings used by C3
// stdlib methods for native collection/vector values. A fixed vector such as
// `double[<3>]` should see both exact-size methods and wildcard declarations
// such as `double[<*>].normalize`.
func nativeCollectionReceiverQueryNames(valueType symbols.Type) []string {
	if !valueType.IsCollection() || valueType.IsPointer() {
		return nil
	}

	names := []string{}
	collectionSize := valueType.GetCollectionSize()
	if collectionSize.IsSome() {
		names = append(names, fmt.Sprintf("%s[<%d>]", valueType.GetName(), collectionSize.Get()))
	}
	names = append(names, fmt.Sprintf("%s[<*>]", valueType.GetName()))
	return names
}

// nativeCollectionReceiverMatches reports whether a parsed method receiver such
// as `double[<*>]` can be invoked on valueType. The parser stores native vector
// value types as a base scalar plus collection shape, while receiver-method
// declarations keep the source spelling as their type identifier.
func nativeCollectionReceiverMatches(typeIdentifier string, valueType symbols.Type) bool {
	for _, receiver := range nativeCollectionReceiverQueryNames(valueType) {
		if typeIdentifier == receiver {
			return true
		}
	}
	return false
}

// syntheticBuiltinMethodsAlreadyIncluded reports whether receiver methods for a
// source-less built-in shell were already contributed while walking through an
// inline typedef/distinct. This preserves alias-specific method suggestions for
// normal inline typedefs, but avoids duplicating methods when `String` resolves
// to a synthetic member-only shell with the same receiver name.
func syntheticBuiltinMethodsAlreadyIncluded(items []protocol.CompletionItem, parentType symbols.Indexable) bool {
	if parentType.HasSourceCode() || !indexableHasBuiltinLen(parentType) {
		return false
	}

	methodLabelPrefix := parentType.GetName() + "."
	for _, item := range items {
		if strings.HasPrefix(item.Label, methodLabelPrefix) {
			return true
		}
	}

	return false
}

// preferredLexicalReceiverIndexableForCompletion returns a lexical receiver
// only when parser-backed access completion resolved a parent that disagrees
// with the nearest textual receiver declaration.
//
// In incomplete callback-style code, tree-sitter can keep an earlier sibling
// scope alive and bind `descriptor.i` to an older `PoolDescriptor descriptor`
// even though a closer `SystemDescriptor descriptor` callback parameter is
// visible in the current text. Bare-dot completion already avoids that via
// lexical recovery; this helper applies the same correction to typed member
// prefixes without disturbing cases where parser lookup and lexical lookup
// agree, including alias/generic paths that collect extra method candidates.
func (s *Search) preferredLexicalReceiverIndexableForCompletion(
	doc *document.Document,
	position symbols.Position,
	state *l.ProjectState,
	symbolInPosition sourcecode.Word,
	current option.Option[symbols.Indexable],
) option.Option[symbols.Indexable] {
	receiverBeforeSymbol := previousAccessPath(symbolInPosition)
	if receiverBeforeSymbol.IsNone() {
		return option.None[symbols.Indexable]()
	}

	receiverType := lexicalReceiverTypeForBareAccess(doc, position, receiverBeforeSymbol.Get().Text())
	if receiverType.IsNone() {
		return option.None[symbols.Indexable]()
	}
	if lexicalReceiverDeclarationCarriesResolutionState(receiverType.Get(), doc.URI, position, state) {
		return option.None[symbols.Indexable]()
	}

	if current.IsSome() && completionParentMatchesLexicalReceiverType(current.Get(), receiverType.Get(), doc.URI, position, state) {
		return option.None[symbols.Indexable]()
	}

	lexicalReceiver := s.lexicalReceiverIndexableForAccess(doc, position, state, symbolInPosition)
	if lexicalReceiver.IsNone() {
		return option.None[symbols.Indexable]()
	}
	if current.IsSome() && isInspectable(current.Get()) && !isInspectable(lexicalReceiver.Get()) {
		return option.None[symbols.Indexable]()
	}

	if current.IsSome() && completionParentsSameDeclaration(current.Get(), lexicalReceiver.Get()) {
		return option.None[symbols.Indexable]()
	}

	return lexicalReceiver
}

// lexicalReceiverDeclarationCarriesResolutionState reports whether the textual
// receiver type is an alias or distinct declaration whose completion behavior
// depends on the parser-backed resolution path.
func lexicalReceiverDeclarationCarriesResolutionState(
	typeName string,
	docId string,
	position symbols.Position,
	state *l.ProjectState,
) bool {
	for _, candidate := range lexicalReceiverTypeCandidates(typeName, docId, position, state) {
		for _, match := range state.SearchByFQN(candidate) {
			switch match.(type) {
			case *symbols.Def, *symbols.Distinct:
				return true
			}
		}
	}

	return false
}

// completionParentMatchesLexicalReceiverType reports whether the parser-backed
// parent already corresponds to the receiver type found in the current text.
func completionParentMatchesLexicalReceiverType(
	parent symbols.Indexable,
	typeExpr string,
	docId string,
	position symbols.Position,
	state *l.ProjectState,
) bool {
	typeName, ok := firstTypeName(typeExpr)
	if !ok {
		return false
	}

	if parent.GetName() == typeName {
		return true
	}

	for _, candidate := range lexicalReceiverTypeCandidates(typeExpr, docId, position, state) {
		if parent.GetFQN() == candidate || parent.GetName() == candidate || parent.GetName() == lastModulePathSegment(candidate) {
			return true
		}
	}

	return false
}

func completionParentsSameDeclaration(left symbols.Indexable, right symbols.Indexable) bool {
	if left.GetFQN() != "" && right.GetFQN() != "" {
		return left.GetFQN() == right.GetFQN()
	}

	return left.GetName() == right.GetName() &&
		left.GetModuleString() == right.GetModuleString() &&
		left.GetKind() == right.GetKind()
}

func lastModulePathSegment(path string) string {
	if separator := strings.LastIndex(path, "::"); separator != -1 {
		return path[separator+2:]
	}

	return path
}

// buildLexicalBareDotCompletionItems returns member/method completions for a
// receiver recovered from raw text when the parser collapses an incomplete
// `receiver.` expression.
func (s *Search) buildLexicalBareDotCompletionItems(
	doc *document.Document,
	position symbols.Position,
	state *l.ProjectState,
	symbolInPosition sourcecode.Word,
) []protocol.CompletionItem {
	lexicalReceiver := s.lexicalReceiverIndexableForAccess(doc, position, state, symbolInPosition)
	if lexicalReceiver.IsNone() {
		return nil
	}

	parentType := lexicalReceiver.Get()
	methodLookup := newMethodCompletionLookupContext(s, state, doc.URI, position)
	if symbolInPosition.PrevAccessPath().Text() == "self" {
		methodLookup = s.selfMethodCompletionLookupContext(doc, position, state, parentType)
	}
	items := []protocol.CompletionItem{}

	switch typedParent := parentType.(type) {
	case *symbols.Def:
		if indexableHasBuiltinLen(typedParent) {
			for _, member := range syntheticMembersForIndexable(typedParent, doc.URI) {
				items = append(items, completionItemForAccessMember(member, symbolInPosition))
			}
		}
		items = append(items, s.buildScopedMethodCompletionsWithContext(methodLookup, parentType, false, symbolInPosition)...)
	case *symbols.Interface:
		for _, child := range typedParent.Children() {
			items = append(items, completionItemForAccessMember(child, symbolInPosition))
		}
	case *symbols.Struct:
		hasLenMember := false
		for _, member := range typedParent.GetMembers() {
			if member.GetName() == "len" {
				hasLenMember = true
			}
			items = append(items, completionItemForAccessMember(member, symbolInPosition))
		}
		if !hasLenMember && indexableHasBuiltinLen(typedParent) {
			member := syntheticLenMember(typedParent.GetModuleString(), doc.URI)
			items = append(items, completionItemForAccessMember(&member, symbolInPosition))
		}
		items = append(items, s.buildScopedMethodCompletionsWithContext(methodLookup, parentType, false, symbolInPosition)...)
	case *symbols.Bitstruct:
		for _, member := range typedParent.Members() {
			items = append(items, completionItemForAccessMember(member, symbolInPosition))
		}
		items = append(items, s.buildScopedMethodCompletionsWithContext(methodLookup, parentType, false, symbolInPosition)...)
	case *symbols.Enum:
		// Lexical bare-dot recovery starts from a recovered receiver value, not
		// only the enum type namespace. Enum values expose associated values
		// through dot access, while C3 still lets enum constants remain useful
		// candidates at this cursor. Explicit type paths such as `Color.` still
		// use the normal parser-backed path and suggest enumerators directly.
		for _, assoc := range typedParent.GetAssociatedValues() {
			items = append(items, completionItemForAccessMember(&assoc, symbolInPosition))
		}
		for _, constant := range typedParent.GetEnumerators() {
			items = append(items, completionItemForAccessMember(constant, symbolInPosition))
		}
		items = append(items, s.buildScopedMethodCompletionsWithContext(methodLookup, parentType, false, symbolInPosition)...)
	default:
		if indexableHasBuiltinLen(parentType) {
			member := syntheticLenMember(parentType.GetModuleString(), doc.URI)
			items = append(items, completionItemForAccessMember(&member, symbolInPosition))
		}
		items = append(items, s.buildScopedMethodCompletionsWithContext(methodLookup, parentType, false, symbolInPosition)...)
	}

	return items
}

// selfMethodCompletionLookupContext builds the receiver-method lookup context
// for lexical `self.` recovery. A speculative parse can restore module
// visibility when a bare dot breaks a block-bodied method, but expression-bodied
// methods may parse less completely after placeholder insertion and lose the
// receiver-method index. In that case, keep the real project state so methods
// already indexed from the user's source are still offered beside struct fields.
func (s *Search) selfMethodCompletionLookupContext(
	doc *document.Document,
	position symbols.Position,
	state *l.ProjectState,
	parentType symbols.Indexable,
) *methodCompletionLookupContext {
	if _, _, speculativeState := s.retryWithPlaceholder(doc, position, state); speculativeState != nil && receiverMethodIndexHasMethods(speculativeState, parentType) {
		return newMethodCompletionLookupContext(s, speculativeState, doc.URI, position)
	}

	return newMethodCompletionLookupContext(s, state, doc.URI, position)
}

// receiverMethodIndexHasMethods reports whether state can answer at least one
// receiver-method query for parentType. It is used only to choose between real
// and speculative lookup states; normal prefix and visibility filtering still
// happens in buildScopedMethodCompletionsWithContext.
func receiverMethodIndexHasMethods(state *l.ProjectState, parentType symbols.Indexable) bool {
	for _, receiver := range methodReceiverQueryNames(parentType) {
		if len(state.SearchReceiverMethods(receiver, "")) > 0 {
			return true
		}
	}

	return false
}

// buildImportCompletionItems returns module-only completions for an import
// target. Unlike ordinary completion, this intentionally scans every canonical
// module because the target module is often not imported yet.
func (s *Search) buildImportCompletionItems(
	doc *document.Document,
	position symbols.Position,
	state *l.ProjectState,
	importContext importCompletionContext,
) []protocol.CompletionItem {
	currentModule := currentModuleAtPosition(doc.URI, position, state)
	var currentModulePtr *symbols.Module
	if currentModule.IsSome() {
		currentModulePtr = currentModule.Get()
	}

	moduleContext := modulePathCompletionContextFromSentence(importContext.target)
	seenLabels := make(map[string]bool)
	var items []protocol.CompletionItem

	if moduleContext.modulePath.IsSome() {
		params := FindSymbolsParams{
			docId:              doc.URI,
			scopedToModulePath: moduleContext.modulePath,
			position:           option.Some(position),
		}

		for _, scopedModule := range s.findModulesInCompletionScope(params, state) {
			module := scopedModule.module
			if module.GetModuleString() == moduleContext.modulePath.Get().GetName() {
				continue
			}
			completionLabel := importModulePathSegmentCompletionLabel(module.GetName(), moduleContext.modulePath.Get().GetName())
			items = appendImportModuleCompletion(items, seenLabels, module, completionLabel, moduleContext.prefix, importContext.editRange)
		}

		return items
	}

	for _, module := range state.GetCanonicalModules(doc.URI) {
		if !moduleVisibleFromCompletionScope(module, currentModulePtr) {
			continue
		}

		completionLabel := moduleCompletionLabel(module, importContext.target, currentModule)
		items = appendImportModuleCompletion(items, seenLabels, module, completionLabel, importContext.target, importContext.editRange)
	}

	return items
}

func importModulePathSegmentCompletionLabel(moduleName string, parentModulePath string) string {
	remainder := strings.TrimPrefix(moduleName, parentModulePath+"::")
	if remainder == moduleName {
		return moduleName
	}
	if separator := strings.Index(remainder, "::"); separator >= 0 {
		return remainder[:separator]
	}

	return remainder
}

// appendImportModuleCompletion appends module when completionLabel matches the
// typed import target and has not already been emitted.
func appendImportModuleCompletion(
	items []protocol.CompletionItem,
	seenLabels map[string]bool,
	module symbols.Indexable,
	completionLabel string,
	typedTarget string,
	editRange protocol.Range,
) []protocol.CompletionItem {
	if !strings.HasPrefix(completionLabel, typedTarget) || seenLabels[completionLabel] {
		return items
	}

	seenLabels[completionLabel] = true
	return append(items, completionItemForModule(module, completionLabel, editRange))
}

// Returns: []CompletionItem | CompletionList | nil
func (s *Search) BuildCompletionList(
	ctx context.CursorContext,
	state *l.ProjectState,
) []protocol.CompletionItem {
	if ctx.IsLiteral {
		return []protocol.CompletionItem{}
	}

	var items []protocol.CompletionItem

	filterMembers := true /*
			symbolInPosition, error := doc.SymbolInPositionDeprecated(
				symbols.Position{
					Line:      uint(position.Line),
					Character: uint(position.Character - 1),
				})
				if error != nil {
			// Probably, theres no symbol at cursor!
			filterMembers = false
		}
	*/

	doc := state.GetDocument(ctx.DocURI)
	unlockDocument := state.LockDocument(doc.URI)
	defer unlockDocument()

	if doc.SourceCode.PositionIsPastLastLine(ctx.Position) {
		return []protocol.CompletionItem{}
	}
	if shouldSuppressCompletionAtCursor(doc.SourceCode.Text, ctx.Position) {
		return []protocol.CompletionItem{}
	}

	symbolInPosition := completionSymbolInPosition(doc, ctx.Position, state.GetUnitModulesByDoc(doc.URI))

	symbolInPosition = recoverDotTriggerAccessPath(
		symbolInPosition,
		ctx.CompletionTrigger)

	if importContext := importCompletionContextAtCursor(doc, ctx.Position); importContext.isImport {
		items = append(items, s.buildImportCompletionItems(doc, ctx.Position, state, importContext)...)
		slices.SortFunc(items, func(a, b protocol.CompletionItem) int {
			return cmp.Compare(strings.ToLower(a.Label), strings.ToLower(b.Label))
		})
		return items
	}

	if initializerItems, isInitializerContext := s.buildInitializerCompletionItems(doc, ctx.Position, state); isInitializerContext {
		return initializerItems
	}

	if !symbolInPosition.HasAccessPath() && !completionPrefixStartsWithMacroMarker(symbolInPosition) {
		if enum, ok := s.findExpectedEnumArgumentAtCursor(doc, ctx.Position, state); ok {
			items = buildExpectedEnumArgumentCompletionItems(enum, symbolInPosition)
			slices.SortFunc(items, func(a, b protocol.CompletionItem) int {
				return cmp.Compare(strings.ToLower(a.Label), strings.ToLower(b.Label))
			})
			return items
		}
	}

	if ctx.CompletionTrigger == "." && symbolInPosition.IsSeparator() && symbolInPosition.Text() == "." {
		if lexicalItems := s.buildLexicalBareDotCompletionItems(doc, ctx.Position, state, symbolInPosition); len(lexicalItems) > 0 {
			return lexicalItems
		}
	}

	// Check if it might be a C3 language keyword
	keywordKind := protocol.CompletionItemKindKeyword
	for keyword := range c3.Keywords() {
		if strings.HasPrefix(keyword, symbolInPosition.Text()) {
			items = append(items, completionItemForLanguageToken(keyword, keywordKind, symbolInPosition))
		}
	}
	for attribute := range c3.Attributes() {
		if strings.HasPrefix(attribute, symbolInPosition.Text()) {
			items = append(items, completionItemForLanguageToken(attribute, keywordKind, symbolInPosition))
		}
	}

	if symbolInPosition.IsSeparator() {
		// Probably, theres no symbol at cursor!
		filterMembers = false
	}
	s.logger.Debug(fmt.Sprintf("building completion list: \"%s\"", symbolInPosition.Text())) //TODO warp %s en "

	// Check if module path is being written/exists. A bare dot with an access
	// path is member completion, even when the client did not include trigger
	// metadata; avoid reclassifying it by scanning raw text around the cursor.
	isCompletingModulePath := false
	possibleModulePath := ""
	if existingModuleSentence, ok := existingModuleSeparatorCompletionSentence(doc.SourceCode.Text, ctx.Position, ctx.CompletionTrigger); ok {
		isCompletingModulePath = true
		possibleModulePath = existingModuleSentence
		symbolInPosition = emptyCompletionWord(ctx.Position)
	} else if !(symbolInPosition.Text() == "." && symbolInPosition.HasAccessPath()) {
		isCompletingModulePath, possibleModulePath = isCompletingAModulePath(doc, ctx.Position)
	}

	moduleCompletionContext := modulePathCompletionContext{
		modulePath: option.None[symbols.ModulePath](),
		prefix:     possibleModulePath,
	}
	if isCompletingModulePath {
		moduleCompletionContext = modulePathCompletionContextFromSentence(possibleModulePath)
		if reflectionItems := s.buildTypeReflectionCompletionItems(moduleCompletionContext, doc, ctx.Position, state); reflectionItems.IsSome() {
			items = append(items, reflectionItems.Get()...)
			slices.SortFunc(items, func(a, b protocol.CompletionItem) int {
				return cmp.Compare(strings.ToLower(a.Label), strings.ToLower(b.Label))
			})
			return items
		}
		if _, _, speculativeState := s.retryWithPlaceholder(doc, ctx.Position, state); speculativeState != nil {
			if reflectionItems := s.buildTypeReflectionCompletionItems(moduleCompletionContext, doc, ctx.Position, speculativeState); reflectionItems.IsSome() {
				items = append(items, reflectionItems.Get()...)
				slices.SortFunc(items, func(a, b protocol.CompletionItem) int {
					return cmp.Compare(strings.ToLower(a.Label), strings.ToLower(b.Label))
				})
				return items
			}
		}
	}

	//isCompletingAChain, prevPosition := isCompletingAChain(doc, position)
	isCompletingAChain := symbolInPosition.HasAccessPath()

	// There are two cases (TBC):
	// User writing a symbol:
	//		user expects either
	//		- autocomplete to suggest loadable symbol names. Including module names!
	//		- help him with autocompleting a module path they are currently writing
	// User completing a chain of calls:
	//		user expects to autocomplete with member/methods of previous children.

	if !isCompletingModulePath && isCompletingAChain {
		// Is writing a symbol child of a parent one.
		// We need to limit the search to subtypes of parent token
		// Let's find parent token
		items = nil

		var methodLookup *methodCompletionLookupContext
		var searchParams sp.SearchParams
		membersReadable := false
		fromDistinct := NotFromDistinct
		initialItems := []protocol.CompletionItem{}
		prevIndexableOption := option.None[symbols.Indexable]()
		bareDotCompletion := symbolInPosition.IsSeparator() && symbolInPosition.Text() == "."
		receiverBeforeSymbol := previousAccessPath(symbolInPosition)
		receiverIsSelf := receiverBeforeSymbol.IsSome() && receiverBeforeSymbol.Get().Text() == "self"

		if reflectionReceiver := s.typeReflectionReceiverForCompletion(doc, ctx.Position, state, symbolInPosition); reflectionReceiver.IsSome() {
			prevIndexableOption = reflectionReceiver
			methodLookup = newMethodCompletionLookupContext(s, state, doc.URI, ctx.Position)
		}

		if prevIndexableOption.IsNone() && receiverIsSelf {
			if lexicalReceiver := s.lexicalReceiverIndexableForAccess(doc, ctx.Position, state, symbolInPosition); lexicalReceiver.IsSome() {
				prevIndexableOption = lexicalReceiver
				methodLookup = s.selfMethodCompletionLookupContext(doc, ctx.Position, state, lexicalReceiver.Get())
			}
		}

		if prevIndexableOption.IsNone() && bareDotCompletion {
			// A bare dot often leaves the current expression syntactically broken,
			// which can make parser-backed lookup lose the local receiver and then
			// spend a long time proving that miss across imported modules. Try the
			// cheap placeholder parse first; it usually restores the receiver scope.
			placeholderDoc, placeholderSymbol, speculativeState := s.retryWithPlaceholder(doc, ctx.Position, state)
			receiverBeforePlaceholder := previousAccessPath(placeholderSymbol)
			if placeholderDoc != nil && speculativeState != nil && receiverBeforePlaceholder.IsSome() {
				placeholderMethodLookup := newMethodCompletionLookupContext(s, speculativeState, doc.URI, ctx.Position)

				searchParams = parentCompletionSearchParams(
					placeholderDoc,
					*speculativeState.GetUnitModulesByDoc(doc.URI),
					placeholderSymbol,
					receiverBeforePlaceholder.Get(),
				)
				membersReadable, fromDistinct, initialItems, prevIndexableOption = s.findParentTypeWithCompletions(
					false,
					placeholderSymbol,
					searchParams,
					speculativeState,
					ctx.Position,
					placeholderMethodLookup,
					FindDebugger{depth: 0, enabled: true},
				)
				items = append(items, initialItems...)
				initialItems = []protocol.CompletionItem{}
				methodLookup = placeholderMethodLookup
			}
		}

		if prevIndexableOption.IsNone() && receiverBeforeSymbol.IsSome() {
			searchParams = parentCompletionSearchParams(
				doc,
				*state.GetUnitModulesByDoc(doc.URI),
				symbolInPosition,
				receiverBeforeSymbol.Get(),
			)

			//	searchParams.scopeMode = AnyPosition
			methodLookup = newMethodCompletionLookupContext(s, state, doc.URI, ctx.Position)
			membersReadable, fromDistinct, initialItems, prevIndexableOption = s.findParentTypeWithCompletions(
				filterMembers,
				symbolInPosition,
				searchParams,
				state,
				ctx.Position,
				methodLookup,
				FindDebugger{depth: 0, enabled: true},
			)
		} else {
			if methodLookup == nil {
				methodLookup = newMethodCompletionLookupContext(s, state, doc.URI, ctx.Position)
			}
		}

		if prevIndexableOption.IsNone() && !bareDotCompletion && receiverBeforeSymbol.IsSome() {
			if recoveredDoc, recoveredState := s.retryWithCompletedStatement(doc, ctx.Position, state); recoveredDoc != nil && recoveredState != nil {
				recoveredSymbol := completionSymbolInPosition(recoveredDoc, ctx.Position, recoveredState.GetUnitModulesByDoc(doc.URI))
				recoveredSymbol = recoverDotTriggerAccessPath(recoveredSymbol, ctx.CompletionTrigger)
				if recoveredReceiver := previousAccessPath(recoveredSymbol); recoveredReceiver.IsSome() {
					recoveredMethodLookup := newMethodCompletionLookupContext(s, recoveredState, doc.URI, ctx.Position)
					searchParams = parentCompletionSearchParams(
						recoveredDoc,
						*recoveredState.GetUnitModulesByDoc(doc.URI),
						recoveredSymbol,
						recoveredReceiver.Get(),
					)
					membersReadable, fromDistinct, initialItems, prevIndexableOption = s.findParentTypeWithCompletions(
						filterMembers,
						recoveredSymbol,
						searchParams,
						recoveredState,
						ctx.Position,
						recoveredMethodLookup,
						FindDebugger{depth: 0, enabled: true},
					)
					if prevIndexableOption.IsSome() {
						symbolInPosition = recoveredSymbol
						methodLookup = recoveredMethodLookup
					}
				}
			}
		}

		if receiverBeforeSymbol.IsSome() && !receiverIsSelf {
			if lexicalReceiver := s.preferredLexicalReceiverIndexableForCompletion(doc, ctx.Position, state, symbolInPosition, prevIndexableOption); lexicalReceiver.IsSome() {
				prevIndexableOption = lexicalReceiver
				methodLookup = newMethodCompletionLookupContext(s, state, doc.URI, ctx.Position)
				membersReadable = false
				fromDistinct = NotFromDistinct
				initialItems = []protocol.CompletionItem{}
			}
		}

		items = append(items, initialItems...)

		if prevIndexableOption.IsNone() && receiverBeforeSymbol.IsSome() && (!bareDotCompletion || ctx.CompletionTrigger == ".") {
			if lexicalReceiver := s.lexicalReceiverIndexableForAccess(doc, ctx.Position, state, symbolInPosition); lexicalReceiver.IsSome() {
				prevIndexableOption = lexicalReceiver
				membersReadable = false
				fromDistinct = NotFromDistinct
				initialItems = []protocol.CompletionItem{}
				if receiverIsSelf {
					methodLookup = s.selfMethodCompletionLookupContext(doc, ctx.Position, state, lexicalReceiver.Get())
				}
			}
		}

		if prevIndexableOption.IsNone() {
			return items
		}

		prevIndexable := prevIndexableOption.Get()
		methodsReadable := receiverMethodsReadableForCompletion(prevIndexable, membersReadable, fromDistinct)
		// fmt.Print(prevIndexable.GetName())

		switch prevIndexable.(type) {

		case *symbols.Def:
			// Opaque typedefs such as `typedef Renderer = void` are not inspectable
			// for fields, but C3 still allows receiver-bound methods on the typedef
			// name. Bare-dot lexical recovery may resolve directly to the typedef, so
			// offer its scoped receiver methods here instead of falling through to an
			// empty member list.
			if indexableHasBuiltinLen(prevIndexable) {
				for _, member := range syntheticMembersForIndexable(prevIndexable, doc.URI) {
					if !filterMembers || strings.HasPrefix(member.GetName(), symbolInPosition.Text()) {
						items = append(items, completionItemForAccessMember(member, symbolInPosition))
					}
				}
			}
			if methodsReadable {
				items = append(items, s.buildScopedMethodCompletionsWithContext(methodLookup, prevIndexable, filterMembers, symbolInPosition)...)
			}

		case *symbols.Distinct:
			// Lexical typed-prefix recovery can resolve directly to an opaque
			// typedef/distinct such as DString. The normal parent-resolution loop
			// contributes these receiver methods before unwrapping the distinct; do
			// the same here when recovery enters the final completion switch directly.
			if methodsReadable {
				items = append(items, s.buildScopedMethodCompletionsWithContext(methodLookup, prevIndexable, filterMembers, symbolInPosition)...)
			}

		case *symbols.Interface:
			for _, child := range prevIndexable.Children() {
				if !filterMembers || strings.HasPrefix(child.GetName(), symbolInPosition.Text()) {
					items = append(items, completionItemForAccessMember(child, symbolInPosition))
				}
			}

		case *symbols.Struct:
			strukt := prevIndexable.(*symbols.Struct)

			// We don't check for 'membersReadable' here since even variables of structs
			// can access its members. In addition, distincts of structs can always
			// access struct members regardless of being inline, so we don't need to
			// check for distinct procedence here either.
			// TODO: Actually, maybe we should check for NOT membersReadable if it is
			// impossible to access Struct.member as a type.
			hasLenMember := false
			for _, member := range strukt.GetMembers() {
				if member.GetName() == "len" {
					hasLenMember = true
				}
				if !filterMembers || strings.HasPrefix(member.GetName(), symbolInPosition.Text()) {
					items = append(items, completionItemForAccessMember(member, symbolInPosition))
				}
			}
			if !hasLenMember && indexableHasBuiltinLen(strukt) {
				member := syntheticLenMember(strukt.GetModuleString(), doc.URI)
				if !filterMembers || strings.HasPrefix(member.GetName(), symbolInPosition.Text()) {
					items = append(items, completionItemForAccessMember(&member, symbolInPosition))
				}
			}

			// If this struct was the base type of a non-inline distinct variable,
			// do not suggest its methods, as they cannot be accessed
			if methodsReadable && !syntheticBuiltinMethodsAlreadyIncluded(items, strukt) {
				items = append(items, s.buildScopedMethodCompletionsWithContext(methodLookup, strukt, filterMembers, symbolInPosition)...)
			}

		case *symbols.Bitstruct:
			bitstruct := prevIndexable.(*symbols.Bitstruct)

			for _, member := range bitstruct.Members() {
				if !filterMembers || strings.HasPrefix(member.GetName(), symbolInPosition.Text()) {
					items = append(items, completionItemForAccessMember(member, symbolInPosition))
				}
			}

			if methodsReadable {
				items = append(items, s.buildScopedMethodCompletionsWithContext(methodLookup, bitstruct, filterMembers, symbolInPosition)...)
			}

		case *symbols.Enumerator:
			enumerator := prevIndexable.(*symbols.Enumerator)

			// Associated values are always available regardless of distinct status.
			for _, assoc := range enumerator.AssociatedValues {
				if !filterMembers || strings.HasPrefix(assoc.GetName(), symbolInPosition.Text()) {
					items = append(items, completionItemForAccessMember(&assoc, symbolInPosition))
				}
			}

			// Add parent enum's methods, but only if this doesn't come from a non-inline distinct.
			if methodsReadable && enumerator.GetModuleString() != "" && enumerator.GetEnumName() != "" {
				items = append(items, s.BuildMethodCompletions(state, enumerator.GetEnumFQN(), filterMembers, symbolInPosition)...)
			}

		case *symbols.FaultConstant:
			constant := prevIndexable.(*symbols.FaultConstant)

			// Add parent fault's methods
			if methodsReadable && constant.GetModuleString() != "" && constant.GetFaultName() != "" {
				items = append(items, s.BuildMethodCompletions(state, constant.GetFaultFQN(), filterMembers, symbolInPosition)...)
			}

		case *symbols.ConstDef:
			constDef := prevIndexable.(*symbols.ConstDef)

			if membersReadable && fromDistinct == NotFromDistinct {
				for _, constant := range constDef.GetConstants() {
					if !filterMembers || strings.HasPrefix(constant.GetName(), symbolInPosition.Text()) {
						items = append(items, completionItemForAccessMember(constant, symbolInPosition))
					}
				}
			}

		case *symbols.Enum:
			enum := prevIndexable.(*symbols.Enum)

			// Accessing MyEnum.VALUE is ok, but not MyEnum.VALUE.VALUE,
			// so don't search for enumerators within enumerators
			// (membersReadable = false).
			// However, 'DistinctEnum.VALUE' is always invalid.
			if membersReadable && fromDistinct == NotFromDistinct {
				for _, enumerator := range enum.GetEnumerators() {
					if !filterMembers || strings.HasPrefix(enumerator.GetName(), symbolInPosition.Text()) {
						items = append(items, completionItemForAccessMember(enumerator, symbolInPosition))
					}
				}
			} else if !membersReadable {
				// This is an enum instance, so we can access associated values.
				// Always valid for distincts, so we don't check this here.
				for _, assoc := range enum.GetAssociatedValues() {
					if !filterMembers || strings.HasPrefix(assoc.GetName(), symbolInPosition.Text()) {
						items = append(items, completionItemForAccessMember(&assoc, symbolInPosition))
					}
				}
			}

			if methodsReadable {
				items = append(items, s.buildScopedMethodCompletionsWithContext(methodLookup, enum, filterMembers, symbolInPosition)...)
			}

		case *symbols.Fault:
			fault := prevIndexable.(*symbols.Fault)

			// Accessing MyFault.VALUE is ok, but not MyFault.VALUE.VALUE,
			// so don't search for constants within constants
			// (membersReadable = false).
			if membersReadable && fromDistinct == NotFromDistinct {
				for _, constant := range fault.GetConstants() {
					if !filterMembers || strings.HasPrefix(constant.GetName(), symbolInPosition.Text()) {
						items = append(items, completionItemForAccessMember(constant, symbolInPosition))
					}
				}
			}

			if methodsReadable {
				items = append(items, s.buildScopedMethodCompletionsWithContext(methodLookup, fault, filterMembers, symbolInPosition)...)
			}
		}
	} else {
		// Find all symbols in module
		completionState := state
		completionDoc := doc
		if moduleCompletionContext.modulePath.IsNone() {
			if recoveredDoc, recoveredState := s.retryWithClosedFunctionBody(doc, ctx.Position, state); recoveredDoc != nil && recoveredState != nil {
				completionDoc = recoveredDoc
				completionState = recoveredState
			} else if recoveredDoc, recoveredState := s.retryWithCompletedStatement(doc, ctx.Position, state); recoveredDoc != nil && recoveredState != nil {
				completionDoc = recoveredDoc
				completionState = recoveredState
			}
		}
		params := FindSymbolsParams{
			docId:              doc.URI,
			scopedToModulePath: moduleCompletionContext.modulePath,
			position:           option.Some(ctx.Position),
		}
		// Search symbols loadable in module located in position
		scopeSymbols := s.findSymbolsInScope(params, completionState)
		if moduleCompletionContext.modulePath.IsNone() {
			scopeSymbols = appendMissingLexicalLocalPrefixSymbols(
				scopeSymbols,
				s.lexicalLocalVariableDeclarationsForPrefix(doc, ctx.Position, state, symbolInPosition.Text()),
			)
		}
		currentModule := currentModuleAtPosition(doc.URI, ctx.Position, completionState)
		seenModuleCompletionLabels := make(map[string]bool)

		for _, storedIdentifier := range scopeSymbols {
			completionLabel := storedIdentifier.GetName()
			if storedIdentifier.GetKind() == protocol.CompletionItemKindModule {
				completionLabel = moduleCompletionLabel(storedIdentifier, symbolInPosition.Text(), currentModule)
			}

			hasPrefix := strings.HasPrefix(completionLabel, symbolInPosition.Text())
			if filterMembers && !hasPrefix {
				continue
			}

			if storedIdentifier.GetKind() == protocol.CompletionItemKindModule {
				if seenModuleCompletionLabels[completionLabel] {
					continue
				}
				seenModuleCompletionLabels[completionLabel] = true

				/*fullSymbolAtCursor, _ := doc.SymbolBeforeCursor(
					symbols.Position{
						Line:      uint(position.Line),
						Character: uint(position.Character) - 1,
					})
				fullSymbolAtCursor.AdvanceEndCharacter()*/
				editRange := symbolInPosition.FullTextRange().ToLSP()

				items = append(items, protocol.CompletionItem{
					Label: completionLabel,
					Kind:  cast.ToPtr(storedIdentifier.GetKind()),
					TextEdit: protocol.TextEdit{
						NewText: completionLabel,
						Range:   editRange,
					},
					Documentation: GetCompletableDocComment(storedIdentifier),
					Detail:        GetCompletionDetail(storedIdentifier),
				})
			} else {
				completionSymbol := s.refineFoundSymbol(storedIdentifier, completionDoc, completionState, ctx.Position, FindDebugger{depth: 0})
				items = append(items, completionItemForScopedSymbol(completionSymbol, symbolInPosition, filterMembers))
			}
		}
	}

	slices.SortFunc(items, func(a, b protocol.CompletionItem) int {
		return cmp.Compare(strings.ToLower(a.Label), strings.ToLower(b.Label))
	})

	return items
}

// receiverMethodsReadableForCompletion reports whether receiver methods may be
// suggested for the resolved left-hand side of an access expression. Methods are
// hidden for type/member namespaces, but explicit enum and fault constants are
// concrete values and can still use their parent receiver methods.
func receiverMethodsReadableForCompletion(indexable symbols.Indexable, membersReadable bool, fromDistinct int) bool {
	if fromDistinct == NonInlineDistinct {
		return false
	}

	switch indexable.(type) {
	case *symbols.Enumerator, *symbols.FaultConstant:
		return true
	}

	return !membersReadable
}

// retryWithPlaceholder works around a tree-sitter parsing limitation where
// a bare dot expression like "c.;" produces an ERROR node, causing local
// variable declarations in the same function body to be lost.
//
// The first attempt patches only the containing function range. That keeps the
// speculative source as small and local as possible for the common case where
// the current function is the only broken parse region. If the containing
// function cannot be located or range patching cannot produce a usable access
// path, the fallback patches all bare separators in the source to preserve the
// previous recovery behavior.
//
// Both attempts parse into an isolated ProjectState built by
// BuildSpeculativeDocumentState. The real ProjectState is never refreshed,
// dirtied, or restored as part of completion.
func (s *Search) retryWithPlaceholder(
	doc *document.Document,
	cursorPos symbols.Position,
	state *l.ProjectState,
) (*document.Document, sourcecode.Word, *l.ProjectState) {
	placeholderDoc, placeholderPos, speculativeState := s.retryWithRecoveredStatement(doc, cursorPos, state)
	if placeholderDoc == nil || speculativeState == nil {
		return nil, sourcecode.Word{}, nil
	}

	placeholderSymbol := placeholderDoc.SourceCode.SymbolInPosition(
		placeholderPos,
		speculativeState.GetUnitModulesByDoc(doc.URI),
	)

	return placeholderDoc, placeholderSymbol, speculativeState
}

// retryWithRecoveredStatement repairs incomplete member/module separators in
// the current callable and then terminates the current physical statement when
// that line is recoverable. The combined recovery is used by completion,
// definition, and hover because all three can lose local declarations when the
// same unfinished expression breaks the parse.
func (s *Search) retryWithRecoveredStatement(
	doc *document.Document,
	cursorPos symbols.Position,
	state *l.ProjectState,
) (*document.Document, symbols.Position, *l.ProjectState) {
	source := doc.SourceCode.Text
	cursorOffset := cursorPos.IndexIn(source)
	if cursorOffset < 0 || cursorOffset > len(source) {
		return nil, symbols.Position{}, nil
	}

	if functionRange, ok := containingFunctionRange(doc, doc.URI, cursorPos, state); ok {
		if modified, newCursorOffset, ok := patchBrokenSeparatorsInRange(source, functionRange, cursorOffset); ok {
			if placeholderDoc, placeholderPos, speculativeState := s.speculativeRecoveredDocument(doc.URI, modified, newCursorOffset, state); placeholderDoc != nil {
				return placeholderDoc, placeholderPos, speculativeState
			}
		}
	}

	modified, newCursorOffset := patchBrokenSeparators(source, cursorOffset)
	return s.speculativeRecoveredDocument(doc.URI, modified, newCursorOffset, state)
}

// retryWithCompletedStatement builds a speculative parse with the current
// physical statement line terminated after the cursor. This recovers function
// ranges and local declarations when the user asks for identifier completion
// inside an unfinished call such as `defer catch sdl::destroyWindow(win`.
func (s *Search) retryWithCompletedStatement(
	doc *document.Document,
	cursorPos symbols.Position,
	state *l.ProjectState,
) (*document.Document, *l.ProjectState) {
	source := doc.SourceCode.Text
	cursorOffset := cursorPos.IndexIn(source)
	if cursorOffset < 0 || cursorOffset > len(source) {
		return nil, nil
	}

	modified, ok := patchIncompleteStatementAtCursor(source, cursorOffset)
	if !ok {
		return nil, nil
	}

	placeholderDoc := document.NewDocument(doc.URI, modified)
	parser := p.NewParser(s.logger)
	speculativeState := state.BuildSpeculativeDocumentState(&placeholderDoc, &parser)
	if containingModule := currentModuleAtPosition(doc.URI, cursorPos, speculativeState); containingModule.IsNone() {
		return nil, nil
	}

	return &placeholderDoc, speculativeState
}

// retryWithClosedFunctionBody builds a speculative parse for the common editing
// state where the user has typed a function header and opening body brace, but
// has not typed the closing brace yet. Tree-sitter cannot always surface that
// function as a declaration, which means parameter locals disappear from empty
// body completions. Inserting the missing brace after the cursor keeps all user
// byte positions up to the cursor stable while letting normal scope lookup see
// the transient function.
func (s *Search) retryWithClosedFunctionBody(
	doc *document.Document,
	cursorPos symbols.Position,
	state *l.ProjectState,
) (*document.Document, *l.ProjectState) {
	source := doc.SourceCode.Text
	cursorOffset := cursorPos.IndexIn(source)
	if cursorOffset < 0 || cursorOffset > len(source) {
		return nil, nil
	}

	suffix, ok := missingFunctionBodyCloseSuffix(source, cursorOffset)
	if !ok {
		return nil, nil
	}

	placeholderDoc := document.NewDocument(doc.URI, source[:cursorOffset]+suffix+source[cursorOffset:])
	parser := p.NewParser(s.logger)
	speculativeState := state.BuildSpeculativeDocumentState(&placeholderDoc, &parser)
	if containingModule := currentModuleAtPosition(doc.URI, cursorPos, speculativeState); containingModule.IsNone() {
		return nil, nil
	}

	return &placeholderDoc, speculativeState
}

// missingFunctionBodyCloseSuffix returns the braces needed to close the
// top-level function body that contains cursorOffset, but only when no matching
// close exists later in the current source. Completed functions return false so
// ordinary empty-body completion is left on the real document state.
func missingFunctionBodyCloseSuffix(source string, cursorOffset int) (string, bool) {
	fnStart, braceStart, ok := textualFunctionBodyStartBeforeCursor(source, cursorOffset)
	if !ok || fnStart > braceStart {
		return "", false
	}

	depth := 0
	depthAtCursor := 0
	for i := braceStart; i < len(source); i++ {
		if i == cursorOffset {
			depthAtCursor = depth
		}

		switch source[i] {
		case '{':
			depth++
		case '}':
			depth--
			if depth == 0 {
				return "", false
			}
		}
	}
	if cursorOffset == len(source) {
		depthAtCursor = depth
	}
	if depthAtCursor <= 0 {
		return "", false
	}

	return "\n" + strings.Repeat("}", depthAtCursor), true
}

// textualFunctionBodyStartBeforeCursor finds the nearest top-level `fn` header
// before cursorOffset and the opening brace for its body. It intentionally uses
// the same lightweight textual strategy as textualContainingFunctionRange so it
// can operate when the syntax tree has already lost the function declaration.
func textualFunctionBodyStartBeforeCursor(source string, cursorOffset int) (int, int, bool) {
	if cursorOffset < 0 || cursorOffset > len(source) {
		return 0, 0, false
	}

	beforeCursor := source[:cursorOffset]
	fnStart, ok := lastFunctionLikeKeywordStart(beforeCursor)
	if !ok {
		return 0, 0, false
	}

	braceStartRelative := strings.Index(source[fnStart:], "{")
	if braceStartRelative < 0 {
		return 0, 0, false
	}
	braceStart := fnStart + braceStartRelative
	if braceStart > cursorOffset {
		return 0, 0, false
	}

	return fnStart, braceStart, true
}

// lastFunctionLikeKeywordStart finds the nearest top-level callable keyword
// start in source text before a completion cursor. It intentionally treats
// macros like functions because both are indexed into ChildrenFunctions and
// both need the same incomplete-body recovery behavior while editing.
func lastFunctionLikeKeywordStart(sourceBeforeCursor string) (int, bool) {
	best := -1
	for _, keyword := range []string{"fn", "macro"} {
		if idx := strings.LastIndex(sourceBeforeCursor, "\n"+keyword+" "); idx >= 0 && idx+1 > best {
			best = idx + 1
		}
		if strings.HasPrefix(sourceBeforeCursor, keyword+" ") && best < 0 {
			best = 0
		}
	}

	if best < 0 {
		return 0, false
	}
	return best, true
}

// containingFunctionRange returns the smallest parsed function range enclosing
// cursorPos in docId. If incomplete syntax has collapsed parsed function ranges,
// it falls back to a textual brace scan so placeholder recovery can still patch
// only the enclosing function instead of the whole source file.
func containingFunctionRange(doc *document.Document, docId string, cursorPos symbols.Position, state *l.ProjectState) (symbols.Range, bool) {
	unitModules := state.GetUnitModulesByDoc(docId)
	if unitModules != nil {
		var best symbols.Range
		found := false
		bestSpan := ^uint(0)
		for _, module := range unitModules.Modules() {
			for _, function := range module.ChildrenFunctions {
				functionRange := function.GetDocumentRange()
				if !functionRange.HasPosition(cursorPos) {
					continue
				}

				span := (functionRange.End.Line - functionRange.Start.Line) + 1
				if !found || span < bestSpan {
					best = functionRange
					bestSpan = span
					found = true
				}
			}
		}
		if found {
			return best, true
		}
	}

	return textualContainingFunctionRange(doc, cursorPos)
}

// textualContainingFunctionRange recovers an enclosing top-level C3 function
// range by scanning source text around cursorPos. It is intentionally used only
// when parsed ranges no longer contain the cursor due to transient incomplete
// code, such as a bare member access after an if/while block.
func textualContainingFunctionRange(doc *document.Document, cursorPos symbols.Position) (symbols.Range, bool) {
	source := doc.SourceCode.Text
	cursorOffset := cursorPos.IndexIn(source)
	if cursorOffset < 0 || cursorOffset > len(source) {
		return symbols.Range{}, false
	}

	beforeCursor := source[:cursorOffset]
	fnStart, ok := lastFunctionLikeKeywordStart(beforeCursor)
	if !ok {
		return symbols.Range{}, false
	}

	braceStartRelative := strings.Index(source[fnStart:], "{")
	if braceStartRelative < 0 {
		return symbols.Range{}, false
	}
	braceStart := fnStart + braceStartRelative
	if braceStart > cursorOffset {
		return symbols.Range{}, false
	}

	depth := 0
	for i := braceStart; i < len(source); i++ {
		switch source[i] {
		case '{':
			depth++
		case '}':
			depth--
			if depth == 0 {
				return symbols.Range{
					Start: doc.SourceCode.OffsetToPosition(fnStart),
					End:   doc.SourceCode.OffsetToPosition(i + 1),
				}, true
			}
		}
	}

	return symbols.Range{
		Start: doc.SourceCode.OffsetToPosition(fnStart),
		End:   doc.SourceCode.OffsetToPosition(len(source)),
	}, true
}

// patchBrokenSeparatorsInRange applies placeholder separator repair only within
// sourceRange and splices the patched range back into source. Cursor adjustment
// is delegated to patchBrokenSeparators for the range-local substring and then
// rebased to the original full-source offset.
func patchBrokenSeparatorsInRange(source string, sourceRange symbols.Range, cursorOffset int) (string, int, bool) {
	start := sourceRange.Start.IndexIn(source)
	end := sourceRange.End.IndexIn(source)
	if start < 0 || end < start || cursorOffset < start || cursorOffset > end || end > len(source) {
		return "", 0, false
	}

	patchedRange, rangeCursorOffset := patchBrokenSeparators(source[start:end], cursorOffset-start)
	modified := source[:start] + patchedRange + source[end:]
	return modified, start + rangeCursorOffset, true
}

// speculativePlaceholder parses modified source into an isolated project state
// and returns the placeholder symbol at newCursorOffset from that speculative
// view. It does not mutate the caller's ProjectState.
func (s *Search) speculativePlaceholder(
	docURI string,
	modified string,
	newCursorOffset int,
	state *l.ProjectState,
) (*document.Document, sourcecode.Word, *l.ProjectState) {
	placeholderDoc, newCursorPos, speculativeState := s.speculativeRecoveredDocument(docURI, modified, newCursorOffset, state)
	if placeholderDoc == nil || speculativeState == nil {
		return nil, sourcecode.Word{}, nil
	}

	placeholderSymbol := placeholderDoc.SourceCode.SymbolInPosition(
		newCursorPos,
		speculativeState.GetUnitModulesByDoc(docURI),
	)

	return placeholderDoc, placeholderSymbol, speculativeState
}

// speculativeRecoveredDocument parses modified source into an isolated project
// state after applying current-line statement recovery when it is safe. The
// caller-provided cursor offset is preserved because all inserted text is after
// or around incomplete separators, and the returned position is computed from
// the final speculative document.
func (s *Search) speculativeRecoveredDocument(
	docURI string,
	modified string,
	newCursorOffset int,
	state *l.ProjectState,
) (*document.Document, symbols.Position, *l.ProjectState) {
	if recovered, ok := patchIncompleteStatementAtCursor(modified, newCursorOffset); ok {
		modified = recovered
	}

	placeholderDoc := document.NewDocument(docURI, modified)
	parser := p.NewParser(s.logger)
	speculativeState := state.BuildSpeculativeDocumentState(&placeholderDoc, &parser)

	newCursorPos := placeholderDoc.SourceCode.OffsetToPosition(newCursorOffset)
	return &placeholderDoc, newCursorPos, speculativeState
}

// patchIncompleteStatementAtCursor inserts the smallest likely statement suffix
// at the end of the cursor's physical line. Any parser-hostile completion token
// bytes are replaced with same-width placeholders so completion token ranges
// continue to refer to the user's real source text.
func patchIncompleteStatementAtCursor(source string, cursorOffset int) (string, bool) {
	if cursorOffset < 0 || cursorOffset > len(source) {
		return "", false
	}

	lineStart := strings.LastIndex(source[:cursorOffset], "\n") + 1
	lineEnd := len(source)
	if newlineIndex := strings.IndexByte(source[cursorOffset:], '\n'); newlineIndex >= 0 {
		lineEnd = cursorOffset + newlineIndex
	}

	line := source[lineStart:lineEnd]
	if !incompleteStatementLineIsRecoverable(line, cursorOffset-lineStart) {
		return "", false
	}

	suffix := statementRecoverySuffix(line)
	if suffix == "" {
		return "", false
	}

	patchedLine := line
	if isRecoverableBareCompletionPrefix(line[:cursorOffset-lineStart], line[cursorOffset-lineStart:]) {
		patchedLine = parserSafeBareCompletionLine(line, cursorOffset-lineStart)
	} else {
		patchedLine = parserSafeCompletionTokenAtCursor(line, cursorOffset-lineStart)
	}

	return source[:lineStart] + patchedLine + suffix + source[lineEnd:], true
}

// incompleteStatementLineIsRecoverable reports whether the cursor line is a
// statement-like expression that can safely be terminated in a speculative parse.
func incompleteStatementLineIsRecoverable(line string, cursorColumn int) bool {
	trimmed := strings.TrimSpace(line)
	if trimmed == "" || strings.HasSuffix(trimmed, ";") || strings.HasSuffix(trimmed, "{") || strings.HasSuffix(trimmed, "}") {
		return false
	}
	if cursorColumn < 0 || cursorColumn > len(line) {
		return false
	}

	beforeCursor := line[:cursorColumn]
	afterCursor := line[cursorColumn:]
	return strings.Contains(beforeCursor, "(") ||
		strings.Contains(afterCursor, ")") ||
		isRecoverableBareCompletionPrefix(beforeCursor, afterCursor) ||
		isRecoverableMemberCompletionPrefix(beforeCursor, afterCursor)
}

// statementRecoverySuffix closes any unbalanced parentheses on line and then
// terminates the line as a statement.
func statementRecoverySuffix(line string) string {
	parenDepth := statementLineParenDepth(line)
	if parenDepth < 0 {
		parenDepth = 0
	}

	return strings.Repeat(")", parenDepth) + ";"
}

// statementLineParenDepth returns the net open parenthesis count on a single
// physical source line, ignoring string literals and line comments.
func statementLineParenDepth(line string) int {
	depth := 0
	inString := false
	escaped := false

	for i := 0; i < len(line); i++ {
		ch := line[i]
		if inString {
			if escaped {
				escaped = false
				continue
			}
			if ch == '\\' {
				escaped = true
				continue
			}
			if ch == '"' {
				inString = false
			}
			continue
		}

		if ch == '"' {
			inString = true
			continue
		}
		if ch == '/' && i+1 < len(line) && line[i+1] == '/' {
			break
		}

		switch ch {
		case '(':
			depth++
		case ')':
			depth--
		}
	}

	return depth
}

// isRecoverableBareCompletionPrefix reports whether a cursor line is just a
// partially typed C3 identifier-like token.
//
// Macro bodies can fail to surface their declaration when the current statement
// is a bare incomplete token such as `s`, `$T`, or `ent`. Terminating only this
// narrow shape with a semicolon gives speculative scope lookup a parseable
// statement without changing more complex broken expressions.
func isRecoverableBareCompletionPrefix(beforeCursor string, afterCursor string) bool {
	if strings.TrimSpace(afterCursor) != "" {
		return false
	}

	prefix := strings.TrimSpace(beforeCursor)
	if prefix == "" {
		return false
	}

	for i := 0; i < len(prefix); i++ {
		ch := prefix[i]
		if isIdentifierByte(ch) || ch == '$' || ch == '#' || ch == '@' {
			continue
		}
		return false
	}

	return true
}

// isRecoverableMemberCompletionPrefix reports whether the current line ends in
// a simple unfinished member access such as `pool.i`, `any_pool.t`, or
// `Type* value = self.items.g`.
//
// These lines are valid completion prefixes while the user is typing, but they
// can keep the surrounding macro body from being indexed until a statement
// terminator exists. The speculative completion parser can safely terminate this
// narrow shape with a semicolon. Only the trailing member expression is
// classified so assignments, returns, and declarations are recoverable without
// accepting unrelated punctuation earlier on the line.
func isRecoverableMemberCompletionPrefix(beforeCursor string, afterCursor string) bool {
	if strings.TrimSpace(afterCursor) != "" {
		return false
	}

	prefix := trailingMemberCompletionPrefix(beforeCursor)
	if prefix == "" || !strings.Contains(prefix, ".") {
		return false
	}
	if strings.HasPrefix(prefix, ".") || strings.HasSuffix(prefix, ".") {
		return false
	}

	for _, segment := range strings.Split(prefix, ".") {
		if !isRecoverableMemberCompletionSegment(segment) {
			return false
		}
	}

	return true
}

// trailingMemberCompletionPrefix returns the simple member-access suffix ending
// at the completion cursor. Earlier operators and declaration syntax are ignored
// so `value = receiver.prefix` can be recovered just like `receiver.prefix`.
func trailingMemberCompletionPrefix(beforeCursor string) string {
	trimmed := strings.TrimRight(beforeCursor, " \t\r")
	end := len(trimmed)
	start := end
	for start > 0 {
		ch := trimmed[start-1]
		if isIdentifierByte(ch) || ch == '.' || ch == '$' || ch == '#' || ch == '@' {
			start--
			continue
		}
		break
	}

	return trimmed[start:end]
}

// isRecoverableMemberCompletionSegment reports whether segment is an
// identifier-like part of an unfinished access path. The first byte cannot be a
// digit so numeric literals such as `3.14` do not masquerade as member access.
func isRecoverableMemberCompletionSegment(segment string) bool {
	if segment == "" {
		return false
	}

	for i := 0; i < len(segment); i++ {
		ch := segment[i]
		if isIdentifierByte(ch) || ch == '$' || ch == '#' || ch == '@' {
			if i == 0 && isDigitByte(ch) {
				return false
			}
			continue
		}
		return false
	}

	return true
}

// parserSafeBareCompletionLine rewrites only the current incomplete token into
// a parser-safe identifier of the same width.
//
// Compile-time macro tokens such as `$T` are valid prefixes for completion but
// not valid standalone statements. The speculative parser only needs the macro
// body to remain parseable so local arguments stay in scope, so this preserves
// byte positions while replacing marker bytes like `$`, `#`, or `@` with `_`.
func parserSafeBareCompletionLine(line string, cursorColumn int) string {
	if cursorColumn < 0 || cursorColumn > len(line) {
		return line
	}

	prefixStart := 0
	for prefixStart < len(line) && (line[prefixStart] == ' ' || line[prefixStart] == '\t') {
		prefixStart++
	}
	prefixEnd := cursorColumn
	for prefixEnd > prefixStart && (line[prefixEnd-1] == ' ' || line[prefixEnd-1] == '\t') {
		prefixEnd--
	}
	if prefixEnd <= prefixStart {
		return line
	}

	patched := []byte(line)
	for i := prefixStart; i < prefixEnd; i++ {
		ch := patched[i]
		if isIdentifierByte(ch) && (i > prefixStart || !isDigitByte(ch)) {
			continue
		}
		patched[i] = '_'
	}

	return string(patched)
}

// parserSafeCompletionTokenAtCursor rewrites the identifier-like token touching
// the cursor when it contains C3 macro marker bytes.
//
// A line such as `component_type_id($T)` is recoverable as a statement, but the
// `$T` expression itself prevents speculative parsing from keeping the enclosing
// macro body in scope. Replacing only that token with a same-width placeholder
// preserves cursor offsets while allowing local macro arguments to be indexed.
func parserSafeCompletionTokenAtCursor(line string, cursorColumn int) string {
	if cursorColumn < 0 || cursorColumn > len(line) {
		return line
	}

	tokenStart := cursorColumn
	for tokenStart > 0 && isCompletionTokenByte(line[tokenStart-1]) {
		tokenStart--
	}

	tokenEnd := cursorColumn
	for tokenEnd < len(line) && isCompletionTokenByte(line[tokenEnd]) {
		tokenEnd++
	}

	if tokenEnd <= tokenStart {
		return line
	}

	hasMacroMarker := false
	for i := tokenStart; i < tokenEnd; i++ {
		if isMacroMarkerByte(line[i]) {
			hasMacroMarker = true
			break
		}
	}
	if !hasMacroMarker {
		return line
	}

	patched := []byte(line)
	for i := tokenStart; i < tokenEnd; i++ {
		ch := patched[i]
		if isIdentifierByte(ch) && (i > tokenStart || !isDigitByte(ch)) {
			continue
		}
		patched[i] = '_'
	}

	return string(patched)
}

// isCompletionTokenByte reports whether ch can appear in an unfinished
// completion token for recovery purposes.
func isCompletionTokenByte(ch byte) bool {
	return isIdentifierByte(ch) || isMacroMarkerByte(ch)
}

// isMacroMarkerByte reports whether ch starts a C3 compile-time macro token.
func isMacroMarkerByte(ch byte) bool {
	return ch == '$' || ch == '#' || ch == '@'
}

// isDigitByte reports whether ch is an ASCII decimal digit.
func isDigitByte(ch byte) bool {
	return ch >= '0' && ch <= '9'
}

// patchBrokenSeparators finds every bare "." and bare "::" in source and
// inserts a placeholder identifier ("_z") so tree-sitter can parse them as
// valid field accesses / module paths. If a bare separator appears at the end
// of a statement line (no semicolon before newline and not inside parentheses),
// a semicolon is also appended.
//
// cursorOffset is the byte offset of the cursor in the original source
// (typically the character right after the trigger separator).
//
// Returns the patched source and the adjusted cursor offset in the new source.
func patchBrokenSeparators(source string, cursorOffset int) (string, int) {
	var b strings.Builder
	b.Grow(len(source) + 64)

	newCursorOffset := cursorOffset
	parenDepth := 0
	i := 0

	for i < len(source) {
		ch := source[i]

		// Track parenthesis depth so we don't insert semicolons inside calls.
		if ch == '(' {
			parenDepth++
		} else if ch == ')' && parenDepth > 0 {
			parenDepth--
		}

		// --- Bare "::" ---
		if ch == ':' && i+1 < len(source) && source[i+1] == ':' && i > 0 {
			prevCh := source[i-1]
			if isIdentChar(prevCh) {
				afterColons := byte(0)
				if i+2 < len(source) {
					afterColons = source[i+2]
				}
				if !isIdentChar(afterColons) {
					b.WriteString("::")
					posAfter := i + 2
					i = posAfter

					b.WriteString("_z")
					if posAfter < cursorOffset {
						newCursorOffset += 2
					}

					newCursorOffset += writeStatementEnding(&b, source, i, parenDepth, posAfter, cursorOffset)
					parenDepth = 0 // closing parens resets depth
					continue
				}
			}
		}

		// --- Bare "." ---
		if ch == '.' && i > 0 {
			prevCh := source[i-1]
			if isIdentChar(prevCh) || prevCh == ')' {
				nextCh := byte(0)
				if i+1 < len(source) {
					nextCh = source[i+1]
				}
				if !isIdentChar(nextCh) {
					b.WriteByte('.')
					posAfter := i + 1
					i = posAfter

					b.WriteString("_z")
					if posAfter < cursorOffset {
						newCursorOffset += 2
					}

					newCursorOffset += writeStatementEnding(&b, source, i, parenDepth, posAfter, cursorOffset)
					parenDepth = 0 // closing parens resets depth
					continue
				}
			}
		}

		b.WriteByte(ch)
		i++
	}

	return b.String(), newCursorOffset
}

// writeStatementEnding appends closing parentheses (if parenDepth > 0) and a
// semicolon (if the rest of the line has none) after a patched separator.
// Returns the number of bytes by which the cursor offset should be increased.
func writeStatementEnding(b *strings.Builder, source string, i int, parenDepth int, posAfter int, cursorOffset int) int {
	shift := 0
	beforeCursor := posAfter < cursorOffset

	if needsSemicolon(source, i) {
		// Close any unclosed parentheses.
		for p := 0; p < parenDepth; p++ {
			b.WriteByte(')')
			if beforeCursor {
				shift++
			}
		}
		b.WriteByte(';')
		if beforeCursor {
			shift++
		}
	} else if parenDepth == 0 {
		// Line already has a semicolon and we're not inside parens — nothing to add.
	}
	// If parenDepth > 0 but there's already a semicolon on this line, we don't
	// close parens because the user may have the closing paren elsewhere.

	return shift
}

// isIdentChar returns true if c is a valid C3 identifier character [a-zA-Z0-9_$].
func isIdentChar(c byte) bool {
	return (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') || c == '_' || c == '$'
}

// needsSemicolon checks whether position i in source is followed (ignoring
// spaces/tabs) by a newline or EOF, meaning the statement has no semicolon.
func needsSemicolon(source string, i int) bool {
	for j := i; j < len(source); j++ {
		switch source[j] {
		case ' ', '\t':
			continue
		case '\n', '\r':
			return true
		case ';':
			return false
		default:
			return false
		}
	}
	// EOF without semicolon
	return true
}

// Returns whether members can be read from the found symbol, the 'fromDistinct' status, the list of
// completions found while resolving distincts in a distinct chain (if any), as well as the final symbol
// found for further completions.
func (s *Search) findParentTypeWithCompletions(
	filterMembers bool,
	symbolInPosition sourcecode.Word,
	searchParams sp.SearchParams,
	state *l.ProjectState,
	completionPosition symbols.Position,
	methodLookup *methodCompletionLookupContext,
	debugger FindDebugger,
) (bool, int, []protocol.CompletionItem, option.Option[symbols.Indexable]) {
	prevIndexableResult := s.findInParentSymbols(searchParams, state, debugger)
	membersReadable := prevIndexableResult.membersReadable
	fromDistinct := prevIndexableResult.fromDistinct
	items := []protocol.CompletionItem{}
	if prevIndexableResult.IsNone() {
		return membersReadable, fromDistinct, items, prevIndexableResult.result
	}
	symbolsHierarchy := []symbols.Indexable{}
	prevIndexable := prevIndexableResult.Get()

	// Receiver methods are only valid when completion starts from a concrete
	// instance. Type/member namespaces can expose fields, constants, or
	// enumerators, but not receiver methods.
	methodsReadable := !membersReadable && (fromDistinct == NotFromDistinct || fromDistinct == InlineDistinct)

	// Use a loop to iteratively resolve and add completions of distincts in a distinct
	// chain, that is, a distinct of distinct of ... of (base type).
	// Completions all the way down are valid.
	// This same loop will resolve any distincts pointing to def aliases and such through `s.resolve`.
	// Then, the indexable is converted into its base type, which needs no further resolution.
	protect := 0
	for {
		if protect > 1000 {
			return true, NotFromDistinct, items, option.None[symbols.Indexable]()
		}
		protect++

		distinct, isDistinct := prevIndexable.(*symbols.Distinct)

		// If this distinct was the base type of a non-inline distinct, keep the
		// status of non-inline distinct, since we can no longer access methods
		if isDistinct && fromDistinct != NonInlineDistinct {
			// Complete distinct-exclusive methods, but only if this is the original
			// base type, an instance of it, or an instance of an inline distinct
			// pointing to it.
			if methodsReadable {
				items = append(items, s.buildScopedMethodCompletionsWithContext(methodLookup, distinct, filterMembers, symbolInPosition)...)
			}

			if distinct.IsInline() {
				fromDistinct = InlineDistinct

				// Can only read methods on INSTANCES of inline distincts.
				methodsReadable = methodsReadable && !membersReadable
			} else {
				fromDistinct = NonInlineDistinct
				methodsReadable = false
			}
		}

		if definition, isDefinition := prevIndexable.(*symbols.Def); isDefinition && methodsReadable && !membersReadable && fromDistinct != NonInlineDistinct {
			// Alias receiver methods live on the alias name, while fields and base
			// methods live on the resolved target. Collect the alias namespace before
			// unwrapping so completion can offer both surfaces when they are valid.
			items = append(items, s.buildScopedMethodCompletionsWithContext(methodLookup, definition, filterMembers, symbolInPosition)...)
		}

		if isDistinct || !isInspectable(prevIndexable) {
			symbolsHierarchy = appendResolutionContext(symbolsHierarchy, prevIndexable)
			prevIndexable = s.resolve(prevIndexable, searchParams.DocId().Get(), searchParams.ModuleInCursor(), state, symbolsHierarchy, sourcecode.Word{}, debugger)
			if prevIndexable == nil {
				// No point in trying to complete methods / members when the resolved type is not
				// inspectable and doesn't resolve to anything that is inspectable
				return true, NotFromDistinct, items, option.None[symbols.Indexable]()
			}

			// Important for generic type resolution above
			symbolsHierarchy = appendResolutionContext(symbolsHierarchy, prevIndexable)
		} else {
			// Hit a concrete, inspectable type to analyze, let's proceed.
			break
		}
	}

	var resolvedIndexable option.Option[symbols.Indexable]

	// Might need to do an additional resolution step even if it's inspectable
	switch prevIndexable.(type) {
	case *symbols.StructMember:
		var token sourcecode.Word
		structMember, _ := prevIndexable.(*symbols.StructMember)
		token = sourcecode.NewWord(structMember.GetType().GetName(), prevIndexable.GetIdRange())

		// Resolve a struct member into its field type for completion
		levelSearchParams := sp.NewSearchParamsBuilder().
			//WithSymbol(token.Text()).
			WithSymbolWord(
				sourcecode.NewWord(token.Text(), token.TextRange()),
			).
			WithDocId(prevIndexable.GetDocumentURI()).
			Build()

		resolvedIndexable = s.findClosestSymbolDeclaration(levelSearchParams, state, debugger.goIn()).result
	default:
		resolvedIndexable = option.Some(prevIndexable)
	}

	return membersReadable, fromDistinct, items, resolvedIndexable
}
