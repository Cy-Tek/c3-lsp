# C3 Zed Extension

This extension packages C3 support for Zed with the `c3-lsp` server and the
current `tree-sitter-c3` grammar.

## Why This Exists

The marketplace `c3` extension currently pins `tree-sitter-c3` to
`790a0326833cd647e00d8dec01268aa1ec2e3bdb` (`v0.2.1`). That grammar parses
`/Users/cy-tek/projects/c3/game_engine_2d/src/logger.c3` as one large
`ERROR`/`block_comment_text` starting at `List{String}` in the `Logger` struct,
which causes Zed highlighting to stop for the rest of the file.

This extension pins `tree-sitter-c3` to
`9b4eebce4e8b367acb9d5267f04358d5888b3829` (`v0.10.0`) and uses the matching
highlight and indentation queries from that grammar revision. The newer grammar
parses the same `logger.c3` file through EOF without errors, and the indentation
query gives Zed block, delimiter, switch, case, comment, and string indentation
rules instead of falling back to generic indentation. The query keeps the
upstream C3 structure captures and adds Zed-style delimiter regions for braces,
brackets, and parentheses so Enter after lines such as `) @inline {` indents
inside the new block.

## Local c3-lsp Settings

For this machine, configure Zed to launch the local server binary with the same
toolchain tuple used by the other editors:

```json
{
  "lsp": {
    "c3": {
      "binary": {
        "path": "/Users/cy-tek/projects/c3/c3-lsp/server/bin/c3lsp",
        "arguments": [
          "-c3c-path",
          "/Users/cy-tek/libs/c3/c3c",
          "-stdlib-path",
          "/Users/cy-tek/libs/c3/lib"
        ]
      }
    }
  }
}
```

Without that setting, the extension falls back to `c3lsp` on the worktree PATH.

## Verification

From `assets/tree-sitter-c3`:

```sh
env XDG_CACHE_HOME=/tmp/tree-sitter-cache tree-sitter parse /Users/cy-tek/projects/c3/game_engine_2d/src/logger.c3
env XDG_CACHE_HOME=/tmp/tree-sitter-cache tree-sitter highlight --check /Users/cy-tek/projects/c3/game_engine_2d/src/logger.c3
env XDG_CACHE_HOME=/tmp/tree-sitter-cache tree-sitter query client/zed/languages/c3/indents.scm /Users/cy-tek/projects/c3/game_engine_2d/src/logger.c3
```
