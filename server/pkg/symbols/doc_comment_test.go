package symbols

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestDocCommentDisplayBodyWithContractsRendersSectionedMarkdown(t *testing.T) {
	doc := NewDocCommentBuilder("Builds a triangle kind.\n\nAccepts validated triangle data.").
		WithContract("@param", "[&in] triangle : `Triangle to inspect.`").
		WithContract("@return", "`TriangleKind` for valid triangles.").
		WithContract("@return?", "check_triangle!, io::EOF : `Input could not be read.`").
		WithContract("@require", "triangle != null : \"Triangle pointer must exist.\"").
		WithContract("@ensure", "return != TriangleKind.INVALID").
		WithContract("@pure", "").
		WithContract("@deprecated", "`Use classify_triangle` instead.").
		WithContract("@mycustom", "\"2\"").
		Build()

	expected := strings.Join([]string{
		"### Documentation",
		"",
		"Builds a triangle kind.",
		"",
		"Accepts validated triangle data.",
		"",
		"### Parameters",
		"",
		"- `triangle` `[&in]` - `Triangle to inspect.`",
		"",
		"### Returns",
		"",
		"- `TriangleKind` for valid triangles.",
		"- `check_triangle!, io::EOF` - `Input could not be read.`",
		"",
		"### Constraints",
		"",
		"- **Requires:** `triangle != null` - \"Triangle pointer must exist.\"",
		"- **Ensures:** `return != TriangleKind.INVALID`",
		"",
		"### Attributes",
		"",
		"- `@pure`",
		"- `@deprecated` - `Use classify_triangle` instead.",
		"",
		"### Custom Annotations",
		"",
		"- `@mycustom` \"2\"",
	}, "\n")

	assert.Equal(t, expected, doc.DisplayBodyWithContracts())
}

func TestDocCommentDisplayBodyWithContractsKeepsOnlyRelevantSections(t *testing.T) {
	doc := NewDocCommentBuilder("").
		WithContract("@param", "value").
		Build()

	assert.Equal(t, "### Parameters\n\n- `value`", doc.DisplayBodyWithContracts())
}

func TestDocCommentRoundTripsThroughJSONCache(t *testing.T) {
	original := NewDocCommentBuilder("Prints a line.").
		WithContract("@param", "[in] format : `The format string`").
		WithContract("@return", "`characters printed`").
		Build()

	data, err := json.Marshal(original)
	assert.NoError(t, err)

	var decoded DocComment
	assert.NoError(t, json.Unmarshal(data, &decoded))

	assert.Equal(t, original.GetBody(), decoded.GetBody())
	assert.Equal(t, original.DisplayBodyWithContracts(), decoded.DisplayBodyWithContracts())
	assert.Len(t, decoded.GetContracts(), 2)
}
