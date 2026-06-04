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
	// Rewind position after previous "("
	docId := utils.NormalizePath(params.TextDocument.URI)
	doc := h.state.GetDocument(docId)
	posOption := doc.SourceCode.RewindBeforePreviousParenthesis(symbols.NewPositionFromLSPPosition(params.Position))

	if posOption.IsNone() {
		return nil, nil
	}

	foundSymbolOption := h.search.FindSymbolDeclarationInWorkspace(
		docId,
		posOption.Get(),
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

	callTarget := doc.SourceCode.SymbolInPosition(posOption.Get(), h.state.GetUnitModulesByDoc(docId))
	omitImplicitReceiver := function.FunctionType() == symbols.Method && callTarget.HasAccessPath()
	argsToStringify, parameters := signatureHelpParameters(function, omitImplicitReceiver)

	// Count number of commas (,) written from previous `(`
	activeParameter := countWrittenArguments(posOption.Get(), doc.SourceCode)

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
	if activeParameter.IsSome() {
		arg := activeParameter.Get()
		signature.ActiveParameter = &arg
	}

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
		label := arg.GetType().String() + " " + arg.GetName()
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

func countWrittenArguments(startArgumentsPosition symbols.Position, s sourcecode.SourceCode) option.Option[uint32] {
	index := startArgumentsPosition.IndexIn(s.Text)
	commas := uint32(0)
	length := len(s.Text)
	for {
		if index >= length {
			break
		}

		if rune(s.Text[index]) == ')' {
			return option.None[uint32]()
		}

		if rune(s.Text[index]) == ',' {
			commas++
		}

		index++
	}

	return option.Some(commas)
}
