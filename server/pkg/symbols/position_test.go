package symbols

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestPosition_IndexIn_clamps_character_past_final_line(t *testing.T) {
	pos := NewPosition(1, 200)

	assert.Equal(t, len("first\nsecond"), pos.IndexIn("first\nsecond"))
}
