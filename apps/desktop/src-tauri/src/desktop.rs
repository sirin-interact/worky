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

// Only the ids of Worky's own entries are accepted.
fn is_host(id: &str) -> bool {
    id.starts_with("h_")
        && (5..=68).contains(&id.len())
        && id
            .bytes()
            .all(|b| b.is_ascii_alphanumeric() || b == b'_' || b == b'-')
}

// Deletes the token that an earlier version kept for a device. Devices are
// known by their keys now, and nothing is written here any more.
#[tauri::command]
pub async fn forget_host_secret(id: String) -> Result<(), String> {
    if !is_host(&id) {
        return Err("invalid device".into());
    }
    tauri::async_runtime::spawn_blocking(move || {
        let store_error = |_| "credential store unavailable".to_string();
        let entry = keyring::Entry::new("com.worky.desktop.remote", &id).map_err(store_error)?;
        match entry.delete_credential() {
            Ok(()) | Err(keyring::Error::NoEntry) => Ok(()),
            Err(error) => Err(store_error(error)),
        }
    })
    .await
    .map_err(|e| e.to_string())?
}

#[cfg(test)]
mod tests {
    use super::*;
    #[test]
    fn only_entries_of_worky_are_deleted() {
        assert!(is_host("h_214b330"));
        for id in ["local", "h_", "h_../abc", "h_a b c", "d_214b330"] {
            assert!(!is_host(id), "{id}");
        }
        assert!(!is_host(&format!("h_{}", "a".repeat(67))));
    }
}
