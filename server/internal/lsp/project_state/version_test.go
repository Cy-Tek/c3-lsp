package project_state

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

// TestSupportedC3Version_targetsC3Version08 locks the default language version
// to the first C3 0.8 line supported by this LSP baseline.
func TestSupportedC3Version_targetsC3Version08(t *testing.T) {
	assert.Equal(t, "0.8.0", SupportedC3Version)
}
