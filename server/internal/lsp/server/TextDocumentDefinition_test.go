package server

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	protocol "github.com/tliron/glsp/protocol_3_16"
)

func TestTextDocumentDefinition_ambiguousBareEnumMemberReturnsLocations(t *testing.T) {
	server := newUsageTestServer(t)
	tempDir := t.TempDir()
	componentPath := filepath.Join(tempDir, "component.c3")
	ecsPath := filepath.Join(tempDir, "ecs.c3")
	registryPath := filepath.Join(tempDir, "registry.c3")
	registerUsageTestDoc(t, server, componentPath, `module ge2d::components;

enum ComponentType : int
{
	TRANSFORM,
	VELOCITY,
}
`)
	registerUsageTestDoc(t, server, ecsPath, `module ge2d::ecs;

enum Component : int
{
	TRANSFORM,
	VELOCITY,
}
`)
	registrySource, position := parseUsageBodyWithCursor(`module ge2d::ecs;

import ge2d::components;

fn void test_registry()
{
	TR|||ANSFORM;
}
`)
	registerUsageTestDoc(t, server, registryPath, registrySource)

	result, err := server.TextDocumentDefinition(nil, &protocol.DefinitionParams{
		TextDocumentPositionParams: protocol.TextDocumentPositionParams{
			TextDocument: protocol.TextDocumentIdentifier{URI: "file://" + registryPath},
			Position:     position.ToLSPPosition(),
		},
	})

	require.NoError(t, err)
	locations, ok := result.([]protocol.Location)
	require.True(t, ok, "expected []Location, got %T", result)
	require.Len(t, locations, 2)
	uris := []string{locations[0].URI, locations[1].URI}
	assert.Condition(t, func() bool {
		return strings.HasSuffix(uris[0], "/component.c3") || strings.HasSuffix(uris[1], "/component.c3")
	})
	assert.Condition(t, func() bool {
		return strings.HasSuffix(uris[0], "/ecs.c3") || strings.HasSuffix(uris[1], "/ecs.c3")
	})
}
