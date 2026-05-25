package c3c

import (
	"testing"

	"github.com/pherrymason/c3-lsp/pkg/option"
	"github.com/stretchr/testify/assert"
)

// TestParseC3VersionOutput_acceptsVersionSuffixes covers 0.8 release versions
// such as 0.8.0_3, which are emitted by c3c but rejected by the old matcher.
func TestParseC3VersionOutput_acceptsVersionSuffixes(t *testing.T) {
	version := parseC3VersionOutput("C3 Compiler Version: 0.8.0_3\n")

	assert.Equal(t, option.Some("0.8.0_3"), version)
}

// TestParseC3VersionOutput_keepsPlainSemanticVersions proves the helper still
// supports historical x.y.z compiler output while broadening the 0.8 suffix.
func TestParseC3VersionOutput_keepsPlainSemanticVersions(t *testing.T) {
	version := parseC3VersionOutput("C3 Compiler Version: 0.7.11\n")

	assert.Equal(t, option.Some("0.7.11"), version)
}

// TestParseC3VersionOutput_returnsNoneForUnexpectedOutput documents the
// fallback path used when c3c is missing or changes its version banner.
func TestParseC3VersionOutput_returnsNoneForUnexpectedOutput(t *testing.T) {
	version := parseC3VersionOutput("not a c3 version")

	assert.Equal(t, option.None[string](), version)
}
