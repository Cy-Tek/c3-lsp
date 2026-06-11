package stdlib

import "strings"

// declarationSurfaceSource returns a byte-preserving stdlib source view whose
// top-level function and macro bodies have been blanked.
//
// Stdlib indexing needs declarations, signatures, docs, and attributes, but not
// executable body contents. Some current stdlib bodies use valid C3 forms that
// the embedded tree-sitter grammar cannot parse yet; those errors can swallow
// all later declarations in the file. Blanking only top-level callable bodies
// keeps declaration ranges stable while preventing body parse recovery from
// hiding receiver methods such as String.split and DString.append.
func declarationSurfaceSource(source string) string {
	normalized := []byte(source)
	scanner := declarationSurfaceScanner{source: source}

	for scanner.offset < len(source) {
		if scanner.inCommentOrString() {
			continue
		}

		switch source[scanner.offset] {
		case '{':
			scanner.depth++
			scanner.offset++
		case '}':
			if scanner.depth > 0 {
				scanner.depth--
			}
			scanner.offset++
		default:
			if scanner.depth == 0 && (scanner.hasKeyword("fn") || scanner.hasKeyword("macro")) {
				if bodyStart, bodyEnd, ok := scanner.callableBodyRange(); ok {
					blankBodyContents(normalized, bodyStart, bodyEnd)
					scanner.offset = bodyEnd + 1
					continue
				}
			}
			scanner.offset++
		}
	}

	return string(normalized)
}

// declarationSurfaceScanner tracks enough lexical state to find top-level C3
// callable declarations without treating strings, comments, or nested blocks as
// new declarations.
type declarationSurfaceScanner struct {
	source string
	offset int
	depth  int
}

// inCommentOrString advances over comments and string-like literals when the
// current offset starts one, returning true when it consumed input.
func (s *declarationSurfaceScanner) inCommentOrString() bool {
	if strings.HasPrefix(s.source[s.offset:], "//") {
		s.offset += 2
		for s.offset < len(s.source) && s.source[s.offset] != '\n' && s.source[s.offset] != '\r' {
			s.offset++
		}
		return true
	}
	if strings.HasPrefix(s.source[s.offset:], "/*") || strings.HasPrefix(s.source[s.offset:], "<*") {
		terminator := "*/"
		if strings.HasPrefix(s.source[s.offset:], "<*") {
			terminator = "*>"
		}
		s.offset += 2
		for s.offset+1 < len(s.source) && s.source[s.offset:s.offset+2] != terminator {
			s.offset++
		}
		if s.offset+1 < len(s.source) {
			s.offset += 2
		}
		return true
	}
	if s.source[s.offset] == '"' || s.source[s.offset] == '`' || s.source[s.offset] == '\'' {
		quote := s.source[s.offset]
		s.offset++
		for s.offset < len(s.source) {
			if s.source[s.offset] == '\\' {
				s.offset += 2
				continue
			}
			if s.source[s.offset] == quote {
				s.offset++
				break
			}
			s.offset++
		}
		return true
	}

	return false
}

// hasKeyword reports whether the current offset starts keyword on token
// boundaries.
func (s *declarationSurfaceScanner) hasKeyword(keyword string) bool {
	end := s.offset + len(keyword)
	if end > len(s.source) || s.source[s.offset:end] != keyword {
		return false
	}

	return isDeclarationSurfaceBoundary(s.source, s.offset-1) && isDeclarationSurfaceBoundary(s.source, end)
}

// callableBodyRange returns the byte range of the braced body that belongs to a
// top-level callable declaration at the current offset.
func (s *declarationSurfaceScanner) callableBodyRange() (int, int, bool) {
	for i := s.offset; i < len(s.source); i++ {
		if startsCommentOrStringAt(s.source, i) {
			i = skipCommentOrString(s.source, i) - 1
			continue
		}

		switch s.source[i] {
		case ';':
			return 0, 0, false
		case '{':
			bodyEnd := matchingDeclarationBodyBrace(s.source, i)
			if bodyEnd == -1 {
				return 0, 0, false
			}
			return i, bodyEnd, true
		}
	}

	return 0, 0, false
}

// blankBodyContents replaces every non-newline byte inside a braced body with a
// space. The outer braces and line structure remain unchanged so parser ranges
// still point at the original declaration surface.
func blankBodyContents(source []byte, bodyStart int, bodyEnd int) {
	for i := bodyStart + 1; i < bodyEnd && i < len(source); i++ {
		if source[i] != '\n' && source[i] != '\r' {
			source[i] = ' '
		}
	}
}

// matchingDeclarationBodyBrace finds the closing brace paired with openIndex,
// skipping comments and string-like literals inside the body.
func matchingDeclarationBodyBrace(source string, openIndex int) int {
	depth := 0
	for i := openIndex; i < len(source); i++ {
		if startsCommentOrStringAt(source, i) {
			i = skipCommentOrString(source, i) - 1
			continue
		}

		switch source[i] {
		case '{':
			depth++
		case '}':
			depth--
			if depth == 0 {
				return i
			}
		}
	}

	return -1
}

// startsCommentOrStringAt reports whether source begins a comment or
// string-like literal at offset.
func startsCommentOrStringAt(source string, offset int) bool {
	return strings.HasPrefix(source[offset:], "//") ||
		strings.HasPrefix(source[offset:], "/*") ||
		strings.HasPrefix(source[offset:], "<*") ||
		source[offset] == '"' ||
		source[offset] == '`' ||
		source[offset] == '\''
}

// skipCommentOrString returns the offset immediately after the comment or
// string-like literal beginning at offset.
func skipCommentOrString(source string, offset int) int {
	if strings.HasPrefix(source[offset:], "//") {
		offset += 2
		for offset < len(source) && source[offset] != '\n' && source[offset] != '\r' {
			offset++
		}
		return offset
	}
	if strings.HasPrefix(source[offset:], "/*") || strings.HasPrefix(source[offset:], "<*") {
		terminator := "*/"
		if strings.HasPrefix(source[offset:], "<*") {
			terminator = "*>"
		}
		offset += 2
		for offset+1 < len(source) && source[offset:offset+2] != terminator {
			offset++
		}
		if offset+1 < len(source) {
			return offset + 2
		}
		return len(source)
	}

	quote := source[offset]
	offset++
	for offset < len(source) {
		if source[offset] == '\\' {
			offset += 2
			continue
		}
		if source[offset] == quote {
			return offset + 1
		}
		offset++
	}

	return offset
}

// isDeclarationSurfaceBoundary reports whether offset is outside an identifier
// token. Out-of-range offsets are boundaries.
func isDeclarationSurfaceBoundary(source string, offset int) bool {
	if offset < 0 || offset >= len(source) {
		return true
	}

	ch := source[offset]
	return !((ch >= 'a' && ch <= 'z') ||
		(ch >= 'A' && ch <= 'Z') ||
		(ch >= '0' && ch <= '9') ||
		ch == '_' ||
		ch == '$' ||
		ch == '@')
}
