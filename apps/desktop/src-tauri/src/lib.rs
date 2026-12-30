// Keep session ownership in workyd, even when it shipped with the desktop app.
mod desktop;
#[cfg(windows)]
mod minimised;
mod mobile;
#[cfg(windows)]
mod update;
use std::path::PathBuf;
use tauri::Manager;

#[cfg(feature = "bundled-daemon")]
fn ensure_daemon(dir: &std::path::Path, port: u16) -> Result<(), String> {
    use std::net::{Ipv4Addr, SocketAddr, TcpStream};
    use std::process::{Command, Stdio};
    use std::time::{Duration, Instant};

    let addr = SocketAddr::from((Ipv4Addr::LOCALHOST, port));
    let listening = || TcpStream::connect_timeout(&addr, Duration::from_millis(120)).is_ok();
    if listening() {
        return Ok(());
    }

    // Resolve only our bundled executable, never a project directory or PATH.
    let daemon = std::env::current_exe()
        .map_err(|e| e.to_string())?
        .with_file_name(format!("workyd{}", std::env::consts::EXE_SUFFIX));
    let mut command = Command::new(&daemon);
    command
        .arg("-config-dir")
        .arg(dir)
        .arg("-addr")
        .arg(addr.to_string())
        .arg("-idle-exit")
        .arg("1m")
        .stdin(Stdio::null())
        .stdout(Stdio::null())
        .stderr(Stdio::null());
    #[cfg(windows)]
    {
        use std::os::windows::process::CommandExt;
        command.creation_flags(0x0800_0000); // CREATE_NO_WINDOW
    }
    let mut child = command
        .spawn()
        .map_err(|e| format!("{}: {e}", daemon.display()))?;
    let start = Instant::now();
    while !listening() {
        if child.try_wait().map_err(|e| e.to_string())?.is_some() {
            // A second instance may have won the race to bind the port.
            if listening() {
                return Ok(());
            }
            return Err("workyd stopped while starting".into());
        }
        if start.elapsed() > Duration::from_secs(15) {
            return Err("workyd does not answer".into());
        }
        std::thread::sleep(Duration::from_millis(80));
    }
    // Closing a window must not kill shells or agents. Reap a later exit
    // when the app is still open, including on Unix.
    std::thread::spawn(move || {
        let _ = child.wait();
    });
    Ok(())
}

fn daemon_endpoint(app: &tauri::AppHandle) -> Result<(PathBuf, u16), String> {
    let dir = match std::env::var_os("WORKY_CONFIG_DIR") {
        Some(path) => PathBuf::from(path),
        None => app
            .path()
            .config_dir()
            .map_err(|e| e.to_string())?
            .join("worky"),
    };
    let port = std::env::var("WORKY_PORT")
        .ok()
        .and_then(|v| v.parse::<u16>().ok())
        .filter(|port| *port != 0)
        .unwrap_or(7433);
    Ok((dir, port))
}

#[tauri::command]
async fn local_connection(app: tauri::AppHandle) -> Result<(String, String), String> {
    let (dir, port) = daemon_endpoint(&app)?;
    tauri::async_runtime::spawn_blocking(move || {
        #[cfg(feature = "bundled-daemon")]
        ensure_daemon(&dir, port)?;
        let token = std::fs::read_to_string(dir.join("token")).map_err(|e| e.to_string())?;
        Ok((
            format!("ws://127.0.0.1:{port}/v1/ws"),
            token.trim().to_string(),
        ))
    })
    .await
    .map_err(|e| e.to_string())?
}

#[cfg_attr(mobile, tauri::mobile_entry_point)]
pub fn run() {
    let app = tauri::Builder::default()
        .plugin(tauri_plugin_opener::init())
        .plugin(tauri_plugin_dialog::init())
        .manage(mobile::Mobile::default())
        .setup(|app| {
            mobile::restore(app.handle());
            Ok(())
        });
    #[cfg(windows)]
    let app = app
        .plugin(tauri_plugin_updater::Builder::new().build())
        .manage(update::Found::default());
    app.invoke_handler(tauri::generate_handler![
        local_connection,
        mobile::mobile_command,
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
