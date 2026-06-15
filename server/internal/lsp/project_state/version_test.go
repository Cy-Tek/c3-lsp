package project_state

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

// TestSupportedC3Version_targetsCurrentPrerelease locks the default language
// version to the C3 prerelease line used by the local toolchain.
func TestSupportedC3Version_targetsCurrentPrerelease(t *testing.T) {
	assert.Equal(t, "0.8.2", SupportedC3Version)
}
