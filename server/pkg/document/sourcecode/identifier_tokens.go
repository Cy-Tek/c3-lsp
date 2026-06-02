package sourcecode

import (
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/pherrymason/c3-lsp/pkg/symbols"
)

// IdentifierToken is a trivia-aware lexical identifier found in a source file.
//
// Text stores the exact source spelling. Range stores editor-facing positions,
// derived from byte offsets through SourceCode.OffsetToPosition so callers do
// not need to maintain a parallel line/character scanner.
type IdentifierToken struct {
	Text  string
	Range symbols.Range
}

// IdentifierTokens returns all identifier-like tokens outside comments and
// quoted literals.
//
// This is intentionally lexical. It is shared by reference fallback scanning
// and the usage-index collector so those callers agree on skipped trivia and on
// editor-facing ranges.
func (s SourceCode) IdentifierTokens() []IdentifierToken {
	tokens := make([]IdentifierToken, 0)
	for offset := 0; offset < len(s.Text); {
		switch {
		case strings.HasPrefix(s.Text[offset:], "//"):
			offset = skipIdentifierLineComment(s.Text, offset)
		case strings.HasPrefix(s.Text[offset:], "/*"):
			offset = skipIdentifierBlock(s.Text, offset, "*/")
		case strings.HasPrefix(s.Text[offset:], "<*"):
			offset = skipIdentifierBlock(s.Text, offset, "*>")
		case s.Text[offset] == '"':
			offset = skipIdentifierQuoted(s.Text, offset, '"')
		case s.Text[offset] == '\'':
			offset = skipIdentifierQuoted(s.Text, offset, '\'')
		default:
			r, size := utf8.DecodeRuneInString(s.Text[offset:])
			if isIdentifierTokenStart(r) {
				startOffset := offset
				offset += size
				for offset < len(s.Text) {
					next, nextSize := utf8.DecodeRuneInString(s.Text[offset:])
					if !isIdentifierTokenPart(next) {
						break
					}
					offset += nextSize
				}

				tokens = append(tokens, IdentifierToken{
					Text: s.Text[startOffset:offset],
					Range: symbols.Range{
						Start: s.OffsetToPosition(startOffset),
						End:   s.OffsetToPosition(offset),
					},
				})
				continue
			}
			offset += size
		}
	}

	return tokens
}

func skipIdentifierLineComment(source string, offset int) int {
	for offset < len(source) {
		if source[offset] == '\n' {
			return offset + 1
		}
		offset++
	}

	return offset
}

func skipIdentifierBlock(source string, offset int, closing string) int {
	for offset < len(source) {
		if strings.HasPrefix(source[offset:], closing) {
			return offset + len(closing)
		}
		_, size := utf8.DecodeRuneInString(source[offset:])
		offset += size
	}

	return offset
}

func skipIdentifierQuoted(source string, offset int, quote byte) int {
	offset++
	escaped := false
	for offset < len(source) {
		current := source[offset]
		_, size := utf8.DecodeRuneInString(source[offset:])
		offset += size
		if escaped {
			escaped = false
			continue
		}
		if current == '\\' {
			escaped = true
			continue
		}
		if current == quote {
			break
		}
	}

	return offset
}

func isIdentifierTokenStart(r rune) bool {
	return unicode.IsLetter(r) || r == '_' || r == '@' || r == '$' || r == '#'
}

func isIdentifierTokenPart(r rune) bool {
	return isIdentifierTokenStart(r) || unicode.IsDigit(r)
}
