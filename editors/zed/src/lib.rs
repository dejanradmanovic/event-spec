//! The Event Spec extension for Zed: starts `event-spec lsp` for YAML files.

use zed_extension_api::{self as zed, LanguageServerId, Result, serde_json, settings::LspSettings};

/// The name of the event-spec binary looked up on `PATH`.
const BINARY: &str = "event-spec";

struct EventSpec;

impl zed::Extension for EventSpec {
    fn new() -> Self {
        EventSpec
    }

    fn language_server_command(
        &mut self,
        id: &LanguageServerId,
        worktree: &zed::Worktree,
    ) -> Result<zed::Command> {
        let binary = LspSettings::for_worktree(id.as_ref(), worktree)
            .ok()
            .and_then(|settings| settings.binary);
        let path = binary
            .as_ref()
            .and_then(|binary| binary.path.clone())
            .or_else(|| worktree.which(BINARY))
            .ok_or_else(|| {
                format!(
                    "{BINARY} isn't on PATH: install it, or set its path in lsp.{id}.binary.path",
                    id = id.as_ref()
                )
            })?;
        let mut env = worktree.shell_env();
        if let Some(extra) = binary.as_ref().and_then(|binary| binary.env.clone()) {
            env.extend(extra);
        }
        Ok(zed::Command {
            command: path,
            args: arguments(binary.and_then(|binary| binary.arguments)),
            env,
        })
    }

    fn language_server_initialization_options(
        &mut self,
        id: &LanguageServerId,
        worktree: &zed::Worktree,
    ) -> Result<Option<serde_json::Value>> {
        let user = LspSettings::for_worktree(id.as_ref(), worktree)
            .ok()
            .and_then(|settings| settings.initialization_options);
        Ok(Some(initialization_options(user)))
    }
}

/// The server's arguments: the user's, or `lsp`. Zed gives an empty list when the settings set
/// only the binary's path, and the CLI needs a subcommand, so an empty list is the default too.
fn arguments(user: Option<Vec<String>>) -> Vec<String> {
    match user {
        Some(args) if !args.is_empty() => args,
        _ => vec!["lsp".to_string()],
    }
}

/// The server's initialization options: the user's, with code actions on, since Zed runs a
/// server's commands only as code actions, and waiting for a workspace, since Zed starts the
/// server in every project with a YAML file. The user can turn either off.
fn initialization_options(user: Option<serde_json::Value>) -> serde_json::Value {
    let mut options = match user {
        Some(serde_json::Value::Object(map)) => map,
        _ => serde_json::Map::new(),
    };
    for key in ["codeActions", "requireWorkspace"] {
        options.entry(key).or_insert(serde_json::Value::Bool(true));
    }
    serde_json::Value::Object(options)
}

zed::register_extension!(EventSpec);

#[cfg(test)]
mod tests {
    use super::*;
    use serde_json::json;

    #[test]
    fn runs_lsp_without_arguments() {
        assert_eq!(arguments(None), ["lsp"]);
        assert_eq!(arguments(Some(vec![])), ["lsp"]);
        assert_eq!(
            arguments(Some(vec!["lsp".into(), "--stdio".into()])),
            ["lsp", "--stdio"]
        );
    }

    #[test]
    fn turns_on_code_actions_and_waiting() {
        assert_eq!(
            initialization_options(None),
            json!({"codeActions": true, "requireWorkspace": true})
        );
    }

    #[test]
    fn keeps_the_users_options() {
        assert_eq!(
            initialization_options(Some(json!({"root": "tracking", "requireWorkspace": false}))),
            json!({"root": "tracking", "codeActions": true, "requireWorkspace": false})
        );
    }

    #[test]
    fn ignores_options_that_arent_an_object() {
        assert_eq!(
            initialization_options(Some(json!("root"))),
            json!({"codeActions": true, "requireWorkspace": true})
        );
    }
}
