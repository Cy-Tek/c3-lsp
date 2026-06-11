package server

import (
	"strings"

	"github.com/pherrymason/c3-lsp/pkg/document/sourcecode"
	"github.com/pherrymason/c3-lsp/pkg/option"
	"github.com/pherrymason/c3-lsp/pkg/symbols"
	"github.com/pherrymason/c3-lsp/pkg/utils"
	"github.com/tliron/glsp"
	protocol "github.com/tliron/glsp/protocol_3_16"
)

// textDocument/signatureHelp: {"context":{"isRetrigger":false,"triggerCharacter":"(","triggerKind":2},"position":{"character":20,"line":8},"textDocument":{"uri":"file:///Volumes/Development/raul/projects/game-dev/raul-game-project/murder-c3/src/main.c3"}}
func (h *Server) TextDocumentSignatureHelp(context *glsp.Context, params *protocol.SignatureHelpParams) (*protocol.SignatureHelp, error) {
	unlockState := h.state.LockRead()
	defer unlockState()

	docId := utils.NormalizePath(params.TextDocument.URI)
	doc := h.state.GetDocument(docId)
	callContext := signatureHelpCallContextAtCursor(doc.SourceCode, symbols.NewPositionFromLSPPosition(params.Position))

	if callContext.IsNone() {
		return nil, nil
	}

	foundSymbolOption := h.search.FindSymbolDeclarationInWorkspace(
		docId,
		callContext.Get().targetPosition,
		h.state,
	)
	if foundSymbolOption.IsNone() {
		return nil, nil
	}

	foundSymbol := foundSymbolOption.Get()
	function, ok := foundSymbol.(*symbols.Function)
	if !ok {
		return nil, nil
	}

	callTarget := doc.SourceCode.SymbolInPosition(callContext.Get().targetPosition, h.state.GetUnitModulesByDoc(docId))
	receiverBoundCall := function.GetTypeIdentifier() != "" && callTarget.HasAccessPath()
	omitImplicitReceiver := receiverBoundCall
	argsToStringify, parameters := signatureHelpParameters(function, omitImplicitReceiver)

	var docs any = nil
	docComment := function.GetDocComment()
	if docComment != nil {
		docs = protocol.MarkupContent{
			Kind:  protocol.MarkupKindMarkdown,
			Value: docComment.DisplayBodyWithContracts(),
		}
	}

	signature := protocol.SignatureInformation{
		Label:         function.GetFQN() + "(" + strings.Join(argsToStringify, ", ") + ")",
		Parameters:    parameters,
		Documentation: docs,
	}
	arg := callContext.Get().activeParameter
	signature.ActiveParameter = &arg

	signatureHelp := protocol.SignatureHelp{
		Signatures: []protocol.SignatureInformation{signature},
	}

	return &signatureHelp, nil
}

// signatureHelpParameters formats the arguments shown in LSP signature help.
// When a receiver method is invoked through member syntax such as `value.foo()`,
// C3 passes the receiver argument implicitly, so the stored first argument should
// not be shown as a parameter the user still needs to type.
func signatureHelpParameters(function *symbols.Function, omitImplicitReceiver bool) ([]string, []protocol.ParameterInformation) {
	parameters := []protocol.ParameterInformation{}
	argsToStringify := []string{}
	args := function.GetArguments()
	if omitImplicitReceiver && len(args) > 0 {
		args = args[1:]
	}

	for _, arg := range args {
		label := signatureHelpParameterLabel(arg)
		argsToStringify = append(argsToStringify, label)
		parameters = append(
			parameters,
			protocol.ParameterInformation{
				Label: label,

				// TODO: Parse '@param' contract text to get param docs
				Documentation: nil,
			},
		)
	}

	return argsToStringify, parameters
}

// signatureHelpParameterLabel formats one parsed function argument for the LSP
// signature-help surface. It includes default values because signature help is
// often the only visible function signature while a user is filling in a call,
// and those defaults describe which arguments can be omitted or overridden.
func signatureHelpParameterLabel(arg *symbols.Variable) string {
	label := arg.GetType().String() + " " + arg.GetName()
	if arg.Arg.Default.IsSome() {
		label += " = " + arg.Arg.Default.Get()
	}

	return label
}

// signatureHelpCallContext describes the call expression whose signature should
// be displayed at the cursor. targetPosition points at the callable token just
// before the opening parenthesis, and activeParameter is the zero-based argument
// index within that call as the user sees it.
type signatureHelpCallContext struct {
	targetPosition  symbols.Position
	activeParameter uint32
}

// signatureHelpCallFrame tracks one delimiter pair while scanning from the
// start of the source to the cursor. Only call-like parentheses increment
// activeParameter on top-level commas; bracket, brace, and grouping frames keep
// commas inside nested expressions from changing the surrounding call argument.
type signatureHelpCallFrame struct {
	kind            byte
	isCall          bool
	targetOffset    int
	activeParameter uint32
}

// signatureHelpCallContextAtCursor returns the innermost active call expression
// containing cursorPosition. The scan is delimiter-aware rather than a comma
// split: commas inside nested function calls, brackets, braces, strings, chars,
// and line comments do not affect the outer call's active parameter.
func signatureHelpCallContextAtCursor(s sourcecode.SourceCode, cursorPosition symbols.Position) option.Option[signatureHelpCallContext] {
	if s.PositionIsPastLastLine(cursorPosition) {
		return option.None[signatureHelpCallContext]()
	}

	cursorOffset := cursorPosition.IndexIn(s.Text)
	if cursorOffset < 0 {
		return option.None[signatureHelpCallContext]()
	}
	if cursorOffset > len(s.Text) {
		cursorOffset = len(s.Text)
	}

	stack := []signatureHelpCallFrame{}
	for i := 0; i < cursorOffset; i++ {
		ch := s.Text[i]

		if ch == '"' || ch == '\'' {
			i = skipQuotedLiteral(s.Text, i, cursorOffset)
			continue
		}
		if ch == '/' && i+1 < cursorOffset && s.Text[i+1] == '/' {
			i = skipLineComment(s.Text, i, cursorOffset)
			continue
		}

		switch ch {
		case '(':
			targetOffset, isCall := signatureHelpCallTargetOffset(s.Text, i)
			stack = append(stack, signatureHelpCallFrame{
				kind:         '(',
				isCall:       isCall,
				targetOffset: targetOffset,
			})
		case '[':
			stack = append(stack, signatureHelpCallFrame{kind: '['})
		case '{':
			stack = append(stack, signatureHelpCallFrame{kind: '{'})
		case ')':
			stack = popMatchingSignatureHelpFrame(stack, '(')
		case ']':
			stack = popMatchingSignatureHelpFrame(stack, '[')
		case '}':
			stack = popMatchingSignatureHelpFrame(stack, '{')
		case ',':
			if len(stack) > 0 && stack[len(stack)-1].kind == '(' && stack[len(stack)-1].isCall {
				stack[len(stack)-1].activeParameter++
			}
		}
	}

	for i := len(stack) - 1; i >= 0; i-- {
		frame := stack[i]
		if !frame.isCall {
			continue
		}
		return option.Some(signatureHelpCallContext{
			targetPosition:  s.OffsetToPosition(frame.targetOffset),
			activeParameter: frame.activeParameter,
		})
	}

	return option.None[signatureHelpCallContext]()
}

// signatureHelpCallTargetOffset returns the offset of the token before an
// opening parenthesis when that parenthesis appears to start a function or
// method call. Grouping parentheses return false so they do not trigger
// signature help on their own.
func signatureHelpCallTargetOffset(source string, openParenOffset int) (int, bool) {
	for i := openParenOffset - 1; i >= 0; i-- {
		switch source[i] {
		case ' ', '\t', '\r', '\n':
			continue
		default:
			return i, utils.IsAZ09_(rune(source[i]))
		}
	}

	return 0, false
}

// popMatchingSignatureHelpFrame removes frames through the nearest matching
// opener. This keeps recovery predictable in temporarily invalid code where a
// user may have extra closing delimiters while editing a call.
func popMatchingSignatureHelpFrame(stack []signatureHelpCallFrame, opener byte) []signatureHelpCallFrame {
	for i := len(stack) - 1; i >= 0; i-- {
		if stack[i].kind == opener {
			return stack[:i]
		}
	}

	return stack
}

// skipQuotedLiteral advances from a string or character quote to its closing
// quote, respecting backslash escapes. If the literal is still open at the
// cursor, the caller will stop scanning at the cursor.
func skipQuotedLiteral(source string, quoteOffset int, cursorOffset int) int {
	quote := source[quoteOffset]
	escaped := false
	for i := quoteOffset + 1; i < cursorOffset; i++ {
		if escaped {
			escaped = false
			continue
		}
		if source[i] == '\\' {
			escaped = true
			continue
		}
		if source[i] == quote {
			return i
		}
	}

	return cursorOffset
}

// skipLineComment advances from a `//` comment to the next newline or cursor.
func skipLineComment(source string, slashOffset int, cursorOffset int) int {
	for i := slashOffset + 2; i < cursorOffset; i++ {
		if source[i] == '\n' {
			return i
		}
	}

	return cursorOffset
}
