use serde_json::{Value, json};
use std::{
    io::{BufRead, BufReader, Write},
    process::{Child, ChildStdin, Command, Stdio},
    sync::{Mutex, mpsc},
    time::Duration,
};
use tauri::Manager;

// Management traffic never goes through the public mobile listener.
struct Worker {
    child: Child,
    input: ChildStdin,
    replies: mpsc::Receiver<String>,
}

impl Worker {
    fn spawn(app: &tauri::AppHandle) -> Result<Self, String> {
        let dir = app
            .path()
            .resource_dir()
            .map_err(|e| e.to_string())?
            .join("mobile");
        let node = dir.join(if cfg!(windows) { "node.exe" } else { "node" });
        let mut cmd = Command::new(node);
        #[cfg(windows)]
        {
            use std::os::windows::process::CommandExt;
            cmd.creation_flags(0x08000000);
        }
        let (config, port) = crate::daemon_endpoint(app)?;
        let mut child = cmd
            .arg(dir.join("bridge.mjs"))
            .env("WORKY_TOKEN_FILE", config.join("token"))
            .env("WORKY_WS", format!("ws://127.0.0.1:{port}/v1/ws"))
            .env("WORKY_DESKTOP_CHILD", "1")
            .env_remove("NODE_OPTIONS")
            .stdin(Stdio::piped())
            .stdout(Stdio::piped())
            .stderr(Stdio::inherit())
            .spawn()
            .map_err(|e| format!("모바일 서비스 실행 실패 · {e}"))?;
        let input = child.stdin.take().unwrap();
        let output = child.stdout.take().unwrap();
        let (tx, replies) = mpsc::sync_channel(1);
        std::thread::spawn(move || {
            for line in BufReader::new(output).lines().map_while(Result::ok) {
                if tx.send(line).is_err() {
                    break;
                }
            }
        });
        Ok(Self {
            child,
            input,
            replies,
        })
    }
    fn call(&mut self, req: Value) -> Result<Value, String> {
        writeln!(self.input, "{req}").map_err(|e| e.to_string())?;
        let reply = self
            .replies
            .recv_timeout(Duration::from_secs(35))
            .map_err(|_| "모바일 서비스가 응답하지 않습니다".to_owned())?;
        serde_json::from_str(&reply).map_err(|e| e.to_string())
    }
}

#[derive(Default)]
pub struct Mobile(Mutex<Option<Worker>>);

fn request(app: &tauri::AppHandle, req: Value) -> Result<Value, String> {
    let state = app.state::<Mobile>();
    let mut lock = state.0.lock().map_err(|e| e.to_string())?;
    if let Some(worker) = lock.as_mut()
        && worker
            .child
            .try_wait()
            .map_err(|e| e.to_string())?
            .is_some()
    {
        *lock = None;
    }
    if lock.is_none() {
        *lock = Some(Worker::spawn(app)?);
    }
    let reply = lock.as_mut().unwrap().call(req);
    if reply.is_err()
        && let Some(mut worker) = lock.take()
    {
        let _ = worker.child.kill();
        let _ = worker.child.wait();
    }
    reply
}

pub fn restore(app: &tauri::AppHandle) {
    if app
        .path()
        .home_dir()
        .is_ok_and(|p| p.join(".worky-mobile/desktop/settings.json").is_file())
    {
        let handle = app.clone();
        std::thread::spawn(move || {
            let _ = request(&handle, json!({"op":"status"}));
        });
    }
}

#[tauri::command]
pub async fn mobile_command(app: tauri::AppHandle, command: Value) -> Result<Value, String> {
    tauri::async_runtime::spawn_blocking(move || request(&app, command))
        .await
        .map_err(|e| e.to_string())?
}
