package server

import (
	"path/filepath"
	"strings"

	"github.com/pherrymason/c3-lsp/pkg/document"
	"github.com/pherrymason/c3-lsp/pkg/fs"
	"github.com/tliron/glsp"
	protocol "github.com/tliron/glsp/protocol_3_16"
)

func (h *Server) TextDocumentDidOpen(context *glsp.Context, params *protocol.DidOpenTextDocumentParams) error {
	/*
		doc, err := h.documents.Open(*params, context.Notify)
		if err != nil {
			//glspServer.Log.Debug("Could not open file document.")
			return err
		}

		if doc != nil {
			h.state.RefreshDocumentIdentifiers(doc, h.parser)
		}
	*/

	langID := params.TextDocument.LanguageID
	if langID != "c3" {
		return nil
	}

	h.indexNearestProjectForOpenedDocument(params.TextDocument.URI)

	doc := document.NewDocumentFromDocURI(params.TextDocument.URI, params.TextDocument.Text, params.TextDocument.Version)
	h.state.RefreshDocumentIdentifiers(doc, h.parser)

	return nil
}

// indexNearestProjectForOpenedDocument ensures a C3 file opened from a nested
// project has its sibling source files available for completion, hover, and
// definition.
//
// Some editors initialize the LSP at a repository root whose own project.json
// excludes implementation subprojects. The opened file is still refreshed from
// the unsaved buffer after indexing, so disk-backed project loading never
// overwrites the user's current edits.
func (h *Server) indexNearestProjectForOpenedDocument(uri string) {
	docPath, err := fs.UriToPath(uri)
	if err != nil {
		return
	}

	projectRoot, found, err := fs.FindC3ProjectRoot(filepath.Dir(docPath))
	if err != nil || !found {
		return
	}

	workspaceRoot := h.state.GetProjectRootURI()
	if workspaceRoot != "" && !pathWithinRoot(projectRoot, workspaceRoot) {
		return
	}

	h.indexProjectRoot(projectRoot)
}

// pathWithinRoot reports whether path is root or one of root's descendants
// after both paths are canonicalized.
func pathWithinRoot(path string, root string) bool {
	canonicalPath := fs.GetCanonicalPath(path)
	canonicalRoot := fs.GetCanonicalPath(root)

	relativePath, err := filepath.Rel(canonicalRoot, canonicalPath)
	if err != nil {
		return false
	}

	return relativePath == "." ||
		(relativePath != ".." &&
			!filepath.IsAbs(relativePath) &&
			!strings.HasPrefix(relativePath, ".."+string(filepath.Separator)))
}
