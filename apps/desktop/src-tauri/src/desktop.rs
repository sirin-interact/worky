use std::path::PathBuf;
use tauri_plugin_dialog::DialogExt;

// The app turns the errors in this file into the user's language.
#[tauri::command]
pub async fn choose_directory(
    app: tauri::AppHandle,
    directory: Option<String>,
    title: String,
) -> Result<Option<String>, String> {
    tauri::async_runtime::spawn_blocking(move || {
        let mut picker = app.dialog().file().set_title(title);
        if let Some(dir) = directory
            .map(PathBuf::from)
            .filter(|d| d.is_absolute() && d.is_dir())
        {
            picker = picker.set_directory(dir);
        }
        picker
            .blocking_pick_folder()
            .map(|file| {
                file.into_path()
                    .map(|p| p.to_string_lossy().into_owned())
                    .map_err(|e| e.to_string())
            })
            .transpose()
    })
    .await
    .map_err(|e| e.to_string())?
}

// Only Worky host ids are accepted. Tie each stored secret to its original
// endpoint so editing a saved address cannot redirect an existing token.
fn check_host(id: &str, address: &str) -> Result<(), String> {
    if !id.starts_with("h_")
        || id.len() > 68
        || id.len() < 5
        || !id
            .bytes()
            .all(|b| b.is_ascii_alphanumeric() || b == b'_' || b == b'-')
        || !(address.starts_with("ws://") || address.starts_with("wss://"))
        || address.contains(['\n', '\r', '\0'])
        || address.len() > 1024
    {
        return Err("invalid device".into());
    }
    Ok(())
}

fn matching_token(data: &str, address: &str) -> Option<String> {
    let (saved, token) = data.split_once('\n')?;
    (saved == address).then(|| token.to_owned())
}

#[tauri::command]
pub async fn host_secret(
    id: String,
    address: String,
    action: String,
    token: Option<String>,
) -> Result<Option<String>, String> {
    check_host(&id, &address)?;
    tauri::async_runtime::spawn_blocking(move || {
        let store_error = |_| "credential store unavailable".to_string();
        let entry = keyring::Entry::new("com.worky.desktop.remote", &id).map_err(store_error)?;
        match action.as_str() {
            "read" => match entry.get_password() {
                Ok(value) => Ok(matching_token(&value, &address)),
                Err(keyring::Error::NoEntry) => Ok(None),
                Err(error) => Err(store_error(error)),
            },
            "write" => {
                let token = token
                    .filter(|s| !s.is_empty() && s.len() <= 1024 && !s.contains(['\r', '\n', '\0']))
                    .ok_or_else(|| "invalid token".to_string())?;
                entry
                    .set_password(&format!("{address}\n{token}"))
                    .map_err(store_error)?;
                Ok(None)
            }
            "delete" => match entry.delete_credential() {
                Ok(()) | Err(keyring::Error::NoEntry) => Ok(None),
                Err(error) => Err(store_error(error)),
            },
            _ => Err("unknown action".into()),
        }
    })
    .await
    .map_err(|e| e.to_string())?
}

#[cfg(test)]
mod tests {
    use super::*;
    #[test]
    fn saved_token_is_scoped_to_a_worky_host_and_exact_url() {
        let address = "wss://box.example/v1/ws";
        assert!(check_host("h_214b330", address).is_ok());
        assert!(check_host("local", address).is_err());
        assert!(check_host("h_../abc", address).is_err());
        assert!(check_host("h_214b330", "ws://host\ntoken").is_err());
        let data = format!("{address}\nexample");
        assert_eq!(matching_token(&data, address).as_deref(), Some("example"));
        assert!(matching_token(&data, "wss://changed.example/v1/ws").is_none());
    }
}
