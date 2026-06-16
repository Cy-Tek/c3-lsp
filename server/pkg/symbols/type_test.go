package symbols

import (
	"testing"

	"github.com/pherrymason/c3-lsp/pkg/option"
	"github.com/stretchr/testify/assert"
)

func TestTypeString_rendersGenericArgumentsInC3Syntax(t *testing.T) {
	signatureType := NewType(false, "Signature", 0, false, false, option.None[int](), "ge2d::ecs")
	listType := NewTypeWithGeneric(false, false, "List", 0, []Type{signatureType}, "std::collections::list")

	assert.Equal(t, "List{Signature}", listType.String())
}
