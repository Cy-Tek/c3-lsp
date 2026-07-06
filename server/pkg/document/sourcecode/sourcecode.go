package sourcecode

import (
	"regexp"
	"strings"
	"unicode/utf8"

	"github.com/pherrymason/c3-lsp/pkg/option"
	"github.com/pherrymason/c3-lsp/pkg/symbols"
	"github.com/pherrymason/c3-lsp/pkg/symbols_table"
	"github.com/pherrymason/c3-lsp/pkg/utils"
)

type symbolLimits struct {
	start int
	end   int
}

type SourceCode struct {
	Text string
}

func NewSourceCode(text string) SourceCode {
	return SourceCode{Text: text}
}

var symbolPattern = regexp.MustCompile(`^[\$@a-zA-Z0-9_]+$`)

// PositionIsPastLastLine reports whether position points to a line that does
// not exist in the source text. LSP clients may transiently send such positions
// after viewport movement near EOF; callers should treat them as empty cursor
// locations rather than clamping to the last token in the file.
func (s SourceCode) PositionIsPastLastLine(position symbols.Position) bool {
	lastLine := uint(0)
	for _, r := range s.Text {
		if r == '\n' {
			lastLine++
		}
	}

	return position.Line > lastLine
}

// Tries to find the symbol under cursor position
func (s SourceCode) SymbolInPosition(cursorPosition symbols.Position, docModules *symbols_table.UnitModules) Word {
	if s.PositionIsPastLastLine(cursorPosition) {
		return NewWordBuilderE().Build()
	}

	index := cursorPosition.IndexIn(s.Text)
	if index >= len(s.Text) {
		if len(s.Text) == 0 {
			return NewWordBuilderE().Build()
		}
		index = len(s.Text) - 1
	}

	baseFound := false
	gettingAccess := false
	gettingModule := false
	ignoreSymbol := false
	insideParenthesis := 0
	insideIndex := 0
	insideBraces := 0

	wb := NewWordBuilderE()
	var accessPath []Word
	var modulePath []Word
	// Generic call arguments (`{RenderSystem}`) are scanned before the identifier
	// they belong to, so hold them until that identifier token is captured.
	var pendingGenericArgs []string

	for {
		if index < 0 {
			break
		}

		limitsOpt := s.getWordIndexLimits(index, true)
		if limitsOpt.IsNone() {
			panic("error")
		}

		limits := limitsOpt.Get()
		symbol := s.Text[limits.start : limits.end+1]
		posRange := symbols.Range{
			Start: s.indexToPosition(limits.start),
			End:   s.indexToPosition(limits.end + 1),
		}

		// Just ignore content inside parenthesis
		if symbolPattern.MatchString(symbol) {
			if gettingAccess && insideBraces > 0 && insideParenthesis == 0 && insideIndex == 0 {
				// Inside a generic call argument list `{...}`: collect the type name
				// so it can be attached to the identifier that owns the braces.
				pendingGenericArgs = append([]string{symbol}, pendingGenericArgs...)
			} else if gettingAccess && insideParenthesis == 0 && insideIndex == 0 && insideBraces == 0 /*!ignoreSymbol*/ {
				accessPath = append([]Word{{
					text:             symbol,
					textRange:        posRange,
					genericArguments: pendingGenericArgs,
				}}, accessPath...)
				pendingGenericArgs = nil
			} else if gettingModule && insideParenthesis == 0 && insideIndex == 0 && insideBraces == 0 /*!ignoreSymbol*/ {
				modulePath = append([]Word{{
					text:      symbol,
					textRange: posRange,
				}}, modulePath...)
			} else if !ignoreSymbol {
				wb.WithText(symbol, posRange)
				if len(pendingGenericArgs) > 0 {
					wb.WithGenericArguments(pendingGenericArgs)
					pendingGenericArgs = nil
				}
				baseFound = true
			}
			index = limits.start - 1
		} else {
			if !baseFound {
				if symbol == "." || symbol == ":" || symbol == "(" || symbol == ")" {
					// Access operators and parentheses: set as base symbol
					// (needed for autocompletion when cursor is on '.' or ':')
					wb.WithText(symbol, posRange)
					baseFound = true
				} else {
					// Non-symbol, non-operator characters (like ';', ' ', '='):
					// skip backwards to find the actual symbol
					index--
					continue
				}
			}

			if symbol == "." {
				gettingAccess = true
			} else if symbol == ":" {
				gettingAccess = false
				gettingModule = true
			} else if gettingAccess && symbol == "]" {
				if insideIndex == 0 {
					accessPath = append([]Word{{
						text:      "[]",
						textRange: posRange,
					}}, accessPath...)
				}
				ignoreSymbol = true
				insideIndex++
			} else if gettingAccess && symbol == "[" && insideIndex > 0 {
				insideIndex--
				if insideIndex == 0 && insideParenthesis == 0 {
					ignoreSymbol = false
				}
			} else if gettingAccess && symbol == "(" {
				insideParenthesis--
				if insideParenthesis < 0 {
					// We've scanned past the opening parenthesis that
					// encloses our cursor (e.g. `foo(b.` — we just
					// passed the `(` before `b`). Everything before
					// this point is irrelevant, so stop scanning.
					if insideIndex == 0 {
						break
					}
					insideParenthesis = 0
				}
				if insideParenthesis == 0 && insideIndex == 0 {
					ignoreSymbol = false
				}
			} else if gettingAccess && symbol == ")" {
				ignoreSymbol = true
				insideParenthesis++
			} else if gettingAccess && symbol == "}" {
				// Generic call arguments such as `getSystem{RenderSystem}(...)`.
				// Skip their contents like a parenthesized argument list so the
				// receiver identifier before the braces is still captured.
				ignoreSymbol = true
				insideBraces++
			} else if gettingAccess && symbol == "{" && insideBraces > 0 {
				insideBraces--
				if insideBraces == 0 && insideParenthesis == 0 && insideIndex == 0 {
					ignoreSymbol = false
				}
			} else if gettingAccess && symbol == "!" && insideParenthesis == 0 && insideIndex == 0 && insideBraces == 0 {
				// Rethrow / force-unwrap operator (`!` or `!!`) between a call and a
				// member access, e.g. `getSystem{T}(r)!.update()`. It does not change
				// the receiver being accessed, so skip it and keep scanning.
			} else if insideParenthesis > 0 || insideIndex > 0 || insideBraces > 0 {

			} else {
				// End
				break
			}
			index--
		}
	}
	wb.WithAccessPath(accessPath).WithModule(modulePath)

	wb = tryToResolveFullModulePaths(wb, docModules, cursorPosition)

	return wb.Build()
}

func (s SourceCode) RewindBeforePreviousParenthesis(cursorPosition symbols.Position) option.Option[symbols.Position] {
	if s.PositionIsPastLastLine(cursorPosition) {
		return option.None[symbols.Position]()
	}

	parentFound := false
	for {
		if cursorPosition.Character == 0 {
			break
		}

		cursorPosition.Character -= 1
		index := cursorPosition.IndexIn(s.Text)
		if index >= len(s.Text) {
			continue
		}

		if parentFound {
			return option.Some(cursorPosition)
		}

		if rune(s.Text[index]) == '(' {
			//fmt.Println("Found at ", cursorPosition.Character)
			parentFound = true
		}
	}

	return option.None[symbols.Position]()
}

func tryToResolveFullModulePaths(wb *WordBuilder, unitModules *symbols_table.UnitModules, cursorPosition symbols.Position) *WordBuilder {
	if len(wb.word.modulePath) == 0 {
		return wb
	}

	paths := []string{}
	for _, m := range wb.word.modulePath {
		paths = append(paths, m.text)
	}
	moduleName := strings.Join(paths, "::")

	// Search if any of the imported modules matches this possible partial module path
	moduleInPosition := unitModules.FindContextModuleInCursorPosition(cursorPosition)
	if moduleInPosition != "" {
		module := unitModules.Get(moduleInPosition)
		for _, importedModule := range module.Imports {
			if strings.HasSuffix(importedModule, "::"+moduleName) {
				wb.WithResolvedModulePath(importedModule)
			}
		}
	}

	return wb
}

// Returns start and end index of symbol present in index.
// If no symbol is found in index, error will be returned
func (s SourceCode) getWordIndexLimits(index int, returnAnyway bool) option.Option[symbolLimits] {
	if index >= len(s.Text) {
		return option.None[symbolLimits]()
	}

	if !utils.IsAZ09_(rune(s.Text[index])) {
		if returnAnyway {
			return option.Some(symbolLimits{index, index})
		} else {
			return option.None[symbolLimits]()
		}
	}

	symbolStart := 0
	for i := index; i >= 0; i-- {
		r := rune(s.Text[i])
		if !utils.IsAZ09_(r) {
			// First invalid character found, that means previous iteration contained first character of symbol
			symbolStart = i + 1
			break
		}
	}

	symbolEnd := len(s.Text) - 1
	for i := index; i < len(s.Text); i++ {
		r := rune(s.Text[i])
		if !utils.IsAZ09_(r) {
			// First invalid character found, that means previous iteration contained last character of symbol
			symbolEnd = i - 1
			break
		}
	}

	if symbolStart > len(s.Text) {
		panic("start limit greater than content")
		//return 0, 0, errors.New("wordStart out of bounds")
	} else if symbolEnd > len(s.Text) {
		panic("end limit greater than content")
		//return 0, 0, errors.New("wordEnd out of bounds")
	} else if symbolStart > symbolEnd {
		panic("start limit greater than end limit")
		//return 0, 0, errors.New("wordStart > wordEnd!")
	}

	return option.Some(symbolLimits{symbolStart, symbolEnd})
}

// OffsetToPosition converts a byte offset into a line/character Position.
func (d SourceCode) OffsetToPosition(index int) symbols.Position {
	return d.indexToPosition(index)
}

func (d SourceCode) indexToPosition(index int) symbols.Position {
	character := 0
	line := 0

	for i := 0; i < len(d.Text); {
		r, size := utf8.DecodeRuneInString(d.Text[i:])
		if i == index {
			// We've reached the wanted position skip and build position
			break
		}

		if r == '\n' {
			// We've found a new line
			line++
			character = 0
		} else {
			character++
		}

		// Advance the correct number of bytes
		i += size
	}

	return symbols.Position{
		Line:      uint(line),
		Character: uint(character),
	}
}

func (s SourceCode) modulePathAtIndex(index int) option.Option[string] {
	/*if !utils.IsAZ09_(rune(s.Text[index])) {
		return option.None[string]()
	}*/

	symbolStart := 0
	for i := index; i >= 0; i-- {
		r := rune(s.Text[i])
		if utils.IsAZ09_(r) || r == ':' {
			// First invalid character found, that means previous iteration contained first character of symbol
			symbolStart = i
		} else {
			break
		}
	}

	return option.Some(s.Text[symbolStart:index])
}
