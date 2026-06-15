package cst

//#include "tree_sitter/parser.h"
//TSLanguage *tree_sitter_c3();
import "C"
import (
	"context"
	"fmt"
	"strings"
	"unsafe"

	sitter "github.com/smacker/go-tree-sitter"
)

var Language *sitter.Language

func init() {
	languagePtr := unsafe.Pointer(C.tree_sitter_c3())
	if languagePtr == nil {
		panic("Couldnt get c3 tree sitter language")
	}
	Language = sitter.NewLanguage(languagePtr)
}

func NewSitterParser() *sitter.Parser {
	parser := sitter.NewParser()
	parser.SetLanguage(Language)

	return parser
}

func GetParsedTreeFromString(source string) *sitter.Tree {
	sourceCode := []byte(normalizeParserInput(source))
	parser := NewSitterParser()
	n, err := parser.ParseCtx(context.Background(), nil, sourceCode)
	if err != nil {
		panic(fmt.Errorf("failed parsing tree: %v", err))
	}

	return n
}

// normalizeParserInput applies byte-preserving source recovery rewrites for C3
// forms that are valid in compiler-facing bindings but unsupported by the
// generated tree-sitter grammar currently embedded in the LSP.
func normalizeParserInput(source string) string {
	source = normalizeFunctionAliasParameters(source)
	source = normalizeExternVariableDeclarations(source)
	source = normalizeNamedArrayTypeSizes(source)
	return source
}

// normalizeFunctionAliasParameters rewrites parameter names inside function
// type aliases to spaces before tree-sitter parses the source. The generated C3
// grammar already accepts type-only function signatures such as
// `alias Callback = fn void (State*);`, while real bindings often use named
// parameters such as `alias Callback = fn void(State* state);`. Replacing only
// valid lowercase value names, and preserving byte length, lets the existing
// grammar recover the full declaration stream without shifting ranges used
// against the original source.
func normalizeFunctionAliasParameters(source string) string {
	normalized := []byte(source)
	searchStart := 0

	for {
		aliasIndex := strings.Index(string(normalized[searchStart:]), "alias")
		if aliasIndex == -1 {
			break
		}
		aliasIndex += searchStart

		semicolonIndex := strings.IndexByte(string(normalized[aliasIndex:]), ';')
		if semicolonIndex == -1 {
			break
		}
		semicolonIndex += aliasIndex

		equalsIndex := strings.IndexByte(string(normalized[aliasIndex:semicolonIndex]), '=')
		if equalsIndex == -1 {
			searchStart = semicolonIndex + 1
			continue
		}
		equalsIndex += aliasIndex

		fnIndex := strings.Index(string(normalized[equalsIndex:semicolonIndex]), "fn")
		if fnIndex == -1 {
			searchStart = semicolonIndex + 1
			continue
		}
		fnIndex += equalsIndex

		openParenIndex := strings.IndexByte(string(normalized[fnIndex:semicolonIndex]), '(')
		if openParenIndex == -1 {
			searchStart = semicolonIndex + 1
			continue
		}
		openParenIndex += fnIndex

		closeParenIndex := matchingCloseParen(normalized, openParenIndex, semicolonIndex)
		if closeParenIndex == -1 {
			searchStart = semicolonIndex + 1
			continue
		}

		blankFunctionAliasParameterNames(normalized, openParenIndex+1, closeParenIndex)
		searchStart = semicolonIndex + 1
	}

	return string(normalized)
}

// normalizeExternVariableDeclarations rewrites `extern Type name @cname(...);`
// declarations into plain variable declarations for parsing. `extern fn`
// declarations are left intact because the grammar already handles them. The
// rewrite blanks the unsupported `extern` keyword and trailing C-name attribute
// without changing byte positions, allowing the symbol walker to keep indexing
// later declarations in generated binding files.
func normalizeExternVariableDeclarations(source string) string {
	normalized := []byte(source)
	searchStart := 0

	for {
		externIndex := strings.Index(string(normalized[searchStart:]), "extern")
		if externIndex == -1 {
			break
		}
		externIndex += searchStart

		if externIndex > 0 && normalized[externIndex-1] == '@' {
			searchStart = externIndex + len("extern")
			continue
		}
		if !isTokenBoundary(normalized, externIndex-1) || !isTokenBoundary(normalized, externIndex+len("extern")) {
			searchStart = externIndex + len("extern")
			continue
		}

		afterExtern := externIndex + len("extern")
		for afterExtern < len(normalized) && isWhitespace(normalized[afterExtern]) {
			afterExtern++
		}
		if hasTokenAt(normalized, afterExtern, "fn") {
			searchStart = afterExtern + len("fn")
			continue
		}

		semicolonIndex := strings.IndexByte(string(normalized[externIndex:]), ';')
		if semicolonIndex == -1 {
			break
		}
		semicolonIndex += externIndex

		blankRange(normalized, externIndex, externIndex+len("extern"))
		if attributeIndex := strings.IndexByte(string(normalized[afterExtern:semicolonIndex]), '@'); attributeIndex != -1 {
			attributeIndex += afterExtern
			blankRange(normalized, attributeIndex, semicolonIndex)
		}

		searchStart = semicolonIndex + 1
	}

	return string(normalized)
}

// normalizeNamedArrayTypeSizes rewrites type array bounds like `[IDSIZE]` to
// empty brackets before parsing.
//
// The embedded grammar accepts literal-sized and unsized array types, while
// generated bindings can use constants as type bounds. The rewrite is
// deliberately limited to brackets that follow a token shaped like a type; doing
// the same rewrite for every bracket pair corrupts ordinary subscript
// expressions such as `text[i]` into invalid `text[ ]` syntax.
func normalizeNamedArrayTypeSizes(source string) string {
	normalized := []byte(source)
	for i := 0; i < len(normalized); i++ {
		if i+1 < len(normalized) && normalized[i] == '/' && normalized[i+1] == '/' {
			i += 2
			for i < len(normalized) && normalized[i] != '\n' && normalized[i] != '\r' {
				i++
			}
			continue
		}
		if i+1 < len(normalized) && normalized[i] == '<' && normalized[i+1] == '*' {
			i += 2
			for i+1 < len(normalized) && !(normalized[i] == '*' && normalized[i+1] == '>') {
				i++
			}
			i++
			continue
		}
		if normalized[i] == '"' {
			i++
			for i < len(normalized) {
				if normalized[i] == '\\' {
					i++
				} else if normalized[i] == '"' {
					break
				}
				i++
			}
			continue
		}
		if normalized[i] != '[' {
			continue
		}
		if !isArrayTypeSuffixContext(normalized, i) {
			continue
		}
		closeIndex := i + 1
		for closeIndex < len(normalized) && normalized[closeIndex] != ']' && normalized[closeIndex] != '\n' && normalized[closeIndex] != '\r' {
			closeIndex++
		}
		if closeIndex >= len(normalized) || normalized[closeIndex] != ']' {
			continue
		}

		contentStart := i + 1
		contentEnd := closeIndex
		for contentStart < contentEnd && isWhitespace(normalized[contentStart]) {
			contentStart++
		}
		for contentEnd > contentStart && isWhitespace(normalized[contentEnd-1]) {
			contentEnd--
		}
		if contentStart == contentEnd || isIntegerLiteral(normalized[contentStart:contentEnd]) {
			i = closeIndex
			continue
		}
		if isIdentifier(normalized[contentStart:contentEnd]) {
			blankRange(normalized, contentStart, contentEnd)
		}
		i = closeIndex
	}

	return string(normalized)
}

// isArrayTypeSuffixContext reports whether `[` appears immediately after a
// token that can begin or extend a type. This keeps the named-array-size
// normalizer focused on declarations such as `char[IDSIZE] name;` and
// `SomeType[COUNT] value;`, while avoiding lowercase expression subscripts.
func isArrayTypeSuffixContext(source []byte, openBracketIndex int) bool {
	tokenStart, tokenEnd := previousToken(source, openBracketIndex)
	if tokenStart == -1 {
		return false
	}

	token := string(source[tokenStart:tokenEnd])
	if isBuiltinTypeToken(token) {
		return true
	}
	if len(token) > 0 && ((token[0] >= 'A' && token[0] <= 'Z') || token[0] == '$' || token[0] == '@') {
		return true
	}

	return token == "]" || token == "*" || token == "?"
}

// previousToken returns the byte range of the token immediately preceding
// beforeIndex, skipping whitespace. Identifier-like tokens are returned as a
// whole; punctuation tokens are returned as a single byte.
func previousToken(source []byte, beforeIndex int) (int, int) {
	index := beforeIndex - 1
	for index >= 0 && isWhitespace(source[index]) {
		index--
	}
	if index < 0 {
		return -1, -1
	}

	if isIdentifierChar(source[index]) {
		end := index + 1
		for index >= 0 && isIdentifierChar(source[index]) {
			index--
		}
		return index + 1, end
	}

	return index, index + 1
}

// isBuiltinTypeToken reports whether token is one of C3's lowercase builtin
// type names. Lowercase user expressions are intentionally excluded from the
// named-array-size rewrite unless they are in this closed set.
func isBuiltinTypeToken(token string) bool {
	switch token {
	case "void", "bool", "char", "ichar", "short", "ushort", "int", "uint", "long", "ulong",
		"int128", "uint128", "float", "double", "float16", "bfloat", "float128", "iptr",
		"uptr", "sz", "usz", "fault", "any", "typeid", "untypedlist":
		return true
	default:
		return false
	}
}

// matchingCloseParen returns the closing parenthesis for the function signature
// parameter list that starts at openParenIndex, stopping before limit.
func matchingCloseParen(source []byte, openParenIndex int, limit int) int {
	depth := 0
	for i := openParenIndex; i < limit; i++ {
		switch source[i] {
		case '(':
			depth++
		case ')':
			depth--
			if depth == 0 {
				return i
			}
		}
	}

	return -1
}

// blankFunctionAliasParameterNames removes trailing parameter identifiers from
// each comma-separated parameter in a function type alias while preserving every
// byte position in the source slice.
func blankFunctionAliasParameterNames(source []byte, start int, end int) {
	parameterStart := start
	nesting := 0
	for i := start; i <= end; i++ {
		atEnd := i == end
		if !atEnd {
			switch source[i] {
			case '(', '{', '[':
				nesting++
			case ')', '}', ']':
				if nesting > 0 {
					nesting--
				}
			}
		}

		if atEnd || (source[i] == ',' && nesting == 0) {
			blankTrailingParameterName(source, parameterStart, i)
			parameterStart = i + 1
		}
	}
}

// blankTrailingParameterName replaces a final named parameter identifier with
// spaces when a parameter has both a type and a name. Type-only parameters are
// left unchanged.
func blankTrailingParameterName(source []byte, start int, end int) {
	for start < end && isWhitespace(source[start]) {
		start++
	}
	for end > start && isWhitespace(source[end-1]) {
		end--
	}
	if start == end || !isIdentifierChar(source[end-1]) {
		return
	}

	nameStart := end - 1
	for nameStart >= start && isIdentifierChar(source[nameStart]) {
		nameStart--
	}
	nameStart++

	if nameStart == start || !isWhitespace(source[nameStart-1]) || (source[nameStart] >= 'A' && source[nameStart] <= 'Z') {
		return
	}

	for i := nameStart; i < end; i++ {
		source[i] = ' '
	}
}

// blankRange replaces source bytes in [start, end) with spaces.
func blankRange(source []byte, start int, end int) {
	for i := start; i < end; i++ {
		source[i] = ' '
	}
}

// hasTokenAt reports whether token starts at index and is not embedded inside a
// longer identifier.
func hasTokenAt(source []byte, index int, token string) bool {
	if index < 0 || index+len(token) > len(source) {
		return false
	}
	if string(source[index:index+len(token)]) != token {
		return false
	}
	return isTokenBoundary(source, index-1) && isTokenBoundary(source, index+len(token))
}

// isTokenBoundary reports whether index is outside an identifier token.
func isTokenBoundary(source []byte, index int) bool {
	return index < 0 || index >= len(source) || !isIdentifierChar(source[index])
}

// isIdentifier reports whether bytes form a plain C3 identifier.
func isIdentifier(bytes []byte) bool {
	if len(bytes) == 0 || (bytes[0] >= '0' && bytes[0] <= '9') {
		return false
	}
	for _, b := range bytes {
		if !isIdentifierChar(b) {
			return false
		}
	}
	return true
}

// isIntegerLiteral reports whether bytes form the numeric array bound already
// accepted by the generated grammar.
func isIntegerLiteral(bytes []byte) bool {
	if len(bytes) == 0 {
		return false
	}
	for _, b := range bytes {
		if b < '0' || b > '9' {
			return false
		}
	}
	return true
}

// isIdentifierChar reports whether b can appear in a C3 identifier used as a
// function parameter name.
func isIdentifierChar(b byte) bool {
	return b == '_' || (b >= 'a' && b <= 'z') || (b >= 'A' && b <= 'Z') || (b >= '0' && b <= '9')
}

// isWhitespace reports whether b is ASCII whitespace in C3 source.
func isWhitespace(b byte) bool {
	return b == ' ' || b == '\t' || b == '\n' || b == '\r'
}

func RunQuery(query *sitter.Query, node *sitter.Node) *sitter.QueryCursor {
	qc := sitter.NewQueryCursor()
	qc.Exec(query, node)

	return qc
}
