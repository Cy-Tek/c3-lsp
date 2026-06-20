package symbols

import (
	"testing"

	"github.com/stretchr/testify/assert"
	protocol "github.com/tliron/glsp/protocol_3_16"
)

func TestFunctionGetKindTreatsReceiverBoundMacrosAsMethods(t *testing.T) {
	returnType := NewTypeFromString("void", "app")
	typeMacro := NewTypeMacro(
		"Registry",
		"init",
		[]string{"self"},
		&returnType,
		"app",
		"file:///project/app.c3",
		NewRange(4, 20, 4, 24),
		NewRange(4, 0, 6, 1),
		protocol.CompletionItemKindFunction,
	)

	assert.Equal(t, protocol.CompletionItemKindMethod, typeMacro.GetKind())
}

func TestFunctionGetKindKeepsModuleMacrosAsFunctions(t *testing.T) {
	returnType := NewTypeFromString("void", "app")
	moduleMacro := NewMacro(
		"spawn",
		nil,
		&returnType,
		"app",
		"file:///project/app.c3",
		NewRange(2, 11, 2, 16),
		NewRange(2, 0, 4, 1),
	)

	assert.Equal(t, protocol.CompletionItemKindFunction, moduleMacro.GetKind())
}
