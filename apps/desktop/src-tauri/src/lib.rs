// Keep session ownership in workyd, even when it shipped with the desktop app.
mod daemon;
mod desktop;
#[cfg(windows)]
mod minimised;
#[cfg(windows)]
mod update;

#[cfg_attr(mobile, tauri::mobile_entry_point)]
pub fn run() {
    let app = tauri::Builder::default()
        .plugin(tauri_plugin_opener::init())
        .plugin(tauri_plugin_dialog::init());
    #[cfg(windows)]
    let app = app
        .plugin(tauri_plugin_updater::Builder::new().build())
        .manage(update::Found::default());
    app.invoke_handler(tauri::generate_handler![
        daemon::local_connection,
        daemon::brought_daemon,
        daemon::stop_daemon,
        desktop::choose_directory,
        desktop::forget_host_secret,
        #[cfg(windows)]
        update::check_update,
        #[cfg(windows)]
        update::download_update,
        #[cfg(windows)]
        update::install_update
    ])
    .on_window_event(|_window, _event| {
        #[cfg(windows)]
        if matches!(_event, tauri::WindowEvent::Resized(_)) {
            minimised::follow(_window);
        }
    })
    .run(tauri::generate_context!())
    .expect("error while running tauri application");
}
