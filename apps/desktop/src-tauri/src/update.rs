// Finds a newer release and puts it in the place of this one. Where it comes
// from and whose signature it needs is in tauri.conf.json, out of the reach of
// the interface.
use std::sync::Mutex;
use std::time::Duration;
use tauri::{AppHandle, Manager, State, ipc::Channel};
use tauri_plugin_updater::{Update, UpdaterExt};

struct Newer {
    update: Update,
    /// The installer, once it is here and its signature has been checked.
    installer: Option<Vec<u8>>,
}

#[derive(Default)]
pub struct Found(Mutex<Option<Newer>>);

#[derive(serde::Serialize)]
pub struct Release {
    version: String,
    /// Whether this app was installed. A portable one can't replace itself.
    installed: bool,
    ready: bool,
}

fn installed() -> bool {
    std::env::current_exe().is_ok_and(|exe| exe.with_file_name("uninstall.exe").is_file())
}

#[tauri::command]
pub async fn check_update(
    app: AppHandle,
    found: State<'_, Found>,
) -> Result<Option<Release>, String> {
    let update = app
        .updater_builder()
        .timeout(Duration::from_secs(20))
        // For the download, which may take long but not stand still.
        .configure_client(|client| client.read_timeout(Duration::from_secs(30)))
        .build()
        .map_err(|e| e.to_string())?
        .check()
        .await
        .map_err(|e| e.to_string())?;
    let mut found = found.0.lock().unwrap();
    // What is here already stays, unless there is something newer still.
    let kept = found.take().and_then(|newer| {
        let same = update.as_ref().is_some_and(|u| {
            u.version == newer.update.version && u.signature == newer.update.signature
        });
        newer.installer.filter(|_| same)
    });
    *found = update.map(|update| Newer {
        update,
        installer: kept,
    });
    Ok(found.as_ref().map(|newer| Release {
        version: newer.update.version.clone(),
        installed: installed(),
        ready: newer.installer.is_some(),
    }))
}

/// Gets the installer, and tells how much of it is here in percent.
#[tauri::command]
pub async fn download_update(
    found: State<'_, Found>,
    progress: Channel<u64>,
) -> Result<(), String> {
    let update = match &*found.0.lock().unwrap() {
        None => return Err("there is no update".into()),
        Some(newer) if newer.installer.is_some() => return Ok(()),
        Some(newer) => newer.update.clone(),
    };
    let (mut size, mut told) = (0, 0);
    let installer = update
        .download(
            |chunk, total| {
                size += chunk as u64;
                let percent = total.map_or(0, |total| (size * 100 / total.max(1)).min(100));
                if percent > told {
                    told = percent;
                    let _ = progress.send(percent);
                }
            },
            || {},
        )
        .await
        .map_err(|e| e.to_string())?;
    *found.0.lock().unwrap() = Some(Newer {
        update,
        installer: Some(installer),
    });
    Ok(())
}

/// Starts the installer and ends the app, which the installer opens again.
#[tauri::command]
pub async fn install_update(app: AppHandle, found: State<'_, Found>) -> Result<(), String> {
    match &*found.0.lock().unwrap() {
        Some(Newer {
            update,
            installer: Some(installer),
        }) => update.install(installer).map_err(|e| {
            // The windows were hidden already, for an end that does not come.
            for window in app.webview_windows().values() {
                let _ = window.show();
            }
            e.to_string()
        }),
        _ => Err("there is no update".into()),
    }
}
