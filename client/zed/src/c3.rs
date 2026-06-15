use zed::settings::LspSettings;
use zed_extension_api::{self as zed, Result};

/// C3 language support for Zed.
///
/// The extension intentionally keeps server discovery small and local. Syntax
/// highlighting comes from the grammar pinned in `extension.toml`; semantic
/// editor behavior comes from whatever `c3` language server binary the user has
/// configured, or from `c3lsp` on the worktree PATH.
struct C3Extension {
    /// Last resolved c3-lsp binary path.
    ///
    /// Zed may ask for the command repeatedly while opening files in the same
    /// worktree. Caching avoids repeated PATH searches while still letting a
    /// configured binary path override the cache on the next request.
    cached_binary_path: Option<String>,
}

impl C3Extension {
    /// Language server id used by Zed settings and `extension.toml`.
    const SERVER_NAME: &'static str = "c3";

    /// Default executable name used when no explicit binary path is configured.
    const DEFAULT_BINARY_NAME: &'static str = "c3lsp";

    /// Builds the command used to launch c3-lsp for a Zed worktree.
    ///
    /// Resolution order mirrors common Zed language extensions:
    /// configured `lsp.c3.binary.path`, cached path, then a PATH lookup for
    /// `c3lsp`. Arguments come from `lsp.c3.binary.arguments`, which keeps
    /// machine-specific paths such as `-c3c-path` and `-stdlib-path` out of the
    /// extension source.
    fn language_server_binary(&mut self, worktree: &zed::Worktree) -> Result<zed::Command> {
        let binary_settings = LspSettings::for_worktree(Self::SERVER_NAME, worktree)
            .ok()
            .and_then(|lsp_settings| lsp_settings.binary);

        let args = binary_settings
            .as_ref()
            .and_then(|binary_settings| binary_settings.arguments.clone())
            .unwrap_or_default();
        let env = worktree.shell_env();

        if let Some(path) = binary_settings.and_then(|binary_settings| binary_settings.path) {
            self.cached_binary_path = Some(path.clone());
            return Ok(zed::Command {
                command: path,
                args,
                env,
            });
        }

        if let Some(path) = self.cached_binary_path.clone() {
            return Ok(zed::Command {
                command: path,
                args,
                env,
            });
        }

        if let Some(path) = worktree.which(Self::DEFAULT_BINARY_NAME) {
            self.cached_binary_path = Some(path.clone());
            return Ok(zed::Command {
                command: path,
                args,
                env,
            });
        }

        Err(format!(
            "{} not found in PATH; configure lsp.{}.binary.path to the c3lsp executable",
            Self::DEFAULT_BINARY_NAME,
            Self::SERVER_NAME,
        ))
    }
}

impl zed::Extension for C3Extension {
    /// Creates an extension instance with no cached server path.
    fn new() -> Self {
        Self {
            cached_binary_path: None,
        }
    }

    /// Returns the command Zed should run for the C3 language server.
    fn language_server_command(
        &mut self,
        _language_server_id: &zed::LanguageServerId,
        worktree: &zed::Worktree,
    ) -> Result<zed::Command> {
        self.language_server_binary(worktree)
    }

    /// Passes through workspace settings configured under `lsp.c3.settings`.
    fn language_server_workspace_configuration(
        &mut self,
        _language_server_id: &zed::LanguageServerId,
        worktree: &zed::Worktree,
    ) -> Result<Option<zed::serde_json::Value>> {
        Ok(LspSettings::for_worktree(Self::SERVER_NAME, worktree)
            .ok()
            .and_then(|lsp_settings| lsp_settings.settings))
    }
}

zed::register_extension!(C3Extension);
