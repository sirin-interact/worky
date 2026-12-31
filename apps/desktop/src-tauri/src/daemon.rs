// Finds this user's workyd, and starts the one beside the app when none runs.
//
// A workyd has a lock on its directory for as long as it runs, and writes down
// there where it listens. A port alone says nothing: another program can have
// it, or the workyd of somebody else on this computer.
use std::fs::{File, OpenOptions, TryLockError};
use std::io::{Read, Seek, SeekFrom, Write};
use std::net::{Ipv4Addr, SocketAddr, TcpListener, TcpStream};
use std::path::{Path, PathBuf};
use std::process::{Child, Command, Stdio};
use std::sync::atomic::{AtomicU64, Ordering};
use std::time::{Duration, Instant};
use tauri::Manager;

/// Whether the app comes with a workyd, as every package of it does.
const BUNDLED: bool = cfg!(feature = "bundled-daemon");

/// How long one may take to start or to stop. A virus scanner can hold a
/// program back for long that it has not seen before.
const LIMIT: Duration = Duration::from_secs(60);

/// How long one that runs may take to write down where it is.
const SILENCE: Duration = Duration::from_secs(5);

/// The process of the workyd that another one may take the place of.
static OLD: AtomicU64 = AtomicU64::new(0);

/// Where a workyd is, by what it has written down.
struct Found {
    addr: SocketAddr,
    token: PathBuf,
    /// Somebody runs it for itself. It is not the app's to replace.
    service: bool,
    pid: u64,
}

impl Found {
    /// Where one is that has not said it: where all have been before.
    fn usual(dir: &Path, port: u16) -> Self {
        Self {
            addr: (Ipv4Addr::LOCALHOST, port).into(),
            token: dir.join("token"),
            service: true,
            pid: 0,
        }
    }

    fn read(text: &[u8], dir: &Path) -> Option<Self> {
        let said: serde_json::Value = serde_json::from_slice(text).ok()?;
        Some(Self {
            addr: said["addr"].as_str()?.parse().ok()?,
            token: said["tokenFile"]
                .as_str()
                .map_or_else(|| dir.join("token"), PathBuf::from),
            // Earlier versions do not say. On Windows an app has started them.
            service: said["service"].as_bool().unwrap_or(!cfg!(windows)),
            pid: said["pid"].as_u64().unwrap_or_default(),
        })
    }
}

/// Whether a workyd has the directory. One that is about to start or to stop
/// has it already, or still.
fn runs(dir: &Path) -> bool {
    OpenOptions::new()
        .read(true)
        .write(true)
        .open(dir.join("workyd.lock"))
        .is_ok_and(|file| matches!(file.try_lock(), Err(TryLockError::WouldBlock)))
}

/// The workyd that has the directory. What one left behind that crashed does
/// not count.
fn find(dir: &Path) -> Option<Found> {
    if !runs(dir) {
        return None;
    }
    Found::read(&std::fs::read(dir.join("workyd.json")).ok()?, dir)
}

fn listens(addr: &SocketAddr) -> std::io::Result<TcpStream> {
    TcpStream::connect_timeout(addr, Duration::from_millis(250))
}

/// Whether a workyd has everything loaded. It listens before that, and can
/// still fail.
fn answers(addr: &SocketAddr) -> bool {
    let ask = || {
        let mut stream = listens(addr)?;
        stream.set_read_timeout(Some(Duration::from_secs(1)))?;
        stream.write_all(
            format!("HEAD / HTTP/1.1\r\nHost: {addr}\r\nConnection: close\r\n\r\n").as_bytes(),
        )?;
        stream.read(&mut [0; 16])
    };
    ask().is_ok_and(|length| length > 0)
}

/// The bundled executable, and never one from a project directory or PATH.
fn workyd() -> Result<Command, String> {
    let path = std::env::current_exe()
        .map_err(|e| e.to_string())?
        .with_file_name(format!("workyd{}", std::env::consts::EXE_SUFFIX));
    let mut command = Command::new(path);
    command.stdin(Stdio::null());
    #[cfg(windows)]
    {
        use std::os::windows::process::CommandExt;
        command.creation_flags(0x0800_0000); // CREATE_NO_WINDOW
    }
    Ok(command)
}

fn unstartable(command: &Command, error: &std::io::Error) -> String {
    let program = Path::new(command.get_program()).display();
    format!("workyd cannot be started\n{program}: {error}")
}

fn start(dir: &Path, port: u16) -> Result<Child, String> {
    // When someone else has the usual port, any will do.
    let port = TcpListener::bind((Ipv4Addr::LOCALHOST, port)).map_or(0, |_| port);
    let mut command = workyd()?;
    command
        .arg("-config-dir")
        .arg(dir)
        .arg("-addr")
        .arg(format!("{}:{port}", Ipv4Addr::LOCALHOST))
        .arg("-idle-exit")
        .arg("1m")
        .stdout(Stdio::null())
        .stderr(Stdio::null());
    command.spawn().map_err(|e| unstartable(&command, &e))
}

/// Finds the workyd that runs, or starts one.
fn reach(dir: &Path, port: u16) -> Result<Found, String> {
    let log = dir.join("workyd.log");
    let logged = log.metadata().map_or(0, |m| m.len());
    let begun = Instant::now();
    let mut started: Option<Child> = None;
    let mut ended = false;
    let mut silent: Option<Instant> = None;
    loop {
        let running = runs(dir);
        let found = find(dir);
        // One can run without having been able to write that down.
        let since = *silent.get_or_insert_with(Instant::now);
        if !running || found.is_some() {
            silent = None;
        }
        let found = found
            .or_else(|| (running && since.elapsed() > SILENCE).then(|| Found::usual(dir, port)));
        // With very much to load it is connected to later.
        let late = begun.elapsed() > LIMIT;
        if let Some(found) = found
            && (answers(&found.addr) || late && listens(&found.addr).is_ok())
        {
            // Closing a window must not kill shells or agents. Reap a later
            // exit when the app is still open, including on Unix.
            if let Some(mut child) = started {
                std::thread::spawn(move || {
                    let _ = child.wait();
                });
            }
            return Ok(found);
        }
        if !running {
            match &mut started {
                None => started = Some(start(dir, port)?),
                Some(child) => {
                    // The one of another window can have been first, and be
                    // about to take the lock.
                    if ended {
                        let why = reason(&log, logged).unwrap_or_default();
                        return Err(format!("workyd stopped while starting\n{why}"));
                    }
                    ended = child.try_wait().map_err(|e| e.to_string())?.is_some();
                }
            }
        }
        if late {
            return Err(format!("workyd does not answer\n{}", log.display()));
        }
        std::thread::sleep(Duration::from_millis(80));
    }
}

/// Why a workyd stopped, from what its log has after `from`.
fn reason(log: &Path, from: u64) -> Option<String> {
    let mut file = File::open(log).ok()?;
    // The log starts over when it gets long.
    let grown = file.metadata().ok()?.len() >= from;
    file.seek(SeekFrom::Start(if grown { from } else { 0 }))
        .ok()?;
    let mut text = Vec::new();
    file.take(256 << 10).read_to_end(&mut text).ok()?;
    last_error(&String::from_utf8_lossy(&text))
}

fn last_error(log: &str) -> Option<String> {
    let (_, said) = log
        .lines()
        .rev()
        .find_map(|line| line.split_once(" msg=\"workyd stopped\" err="))?;
    // Go quotes what has blanks in it, nearly the way JSON does.
    let plain = serde_json::from_str(said);
    Some(plain.unwrap_or_else(|_| said.trim_matches('"').to_string()))
}

fn connection(dir: &Path, port: u16) -> Result<(String, String), String> {
    let found = if BUNDLED {
        reach(dir, port)?
    } else {
        find(dir).unwrap_or_else(|| Found::usual(dir, port))
    };
    // The interface may only connect to this computer itself.
    if found.addr.ip() != Ipv4Addr::LOCALHOST {
        return Err(format!("workyd listens elsewhere\n{}", found.addr));
    }
    let token = std::fs::read_to_string(&found.token)
        .map_err(|e| format!("no token of workyd\n{}: {e}", found.token.display()))?;
    Ok((
        format!("ws://{}/v1/ws", found.addr),
        token.trim().to_string(),
    ))
}

/// The version of the bundled workyd, if that may take the place of the one
/// that runs. To ask it also shows that it can run, before another ends for it.
fn brought(dir: &Path) -> Option<String> {
    if !BUNDLED || cfg!(debug_assertions) {
        return None;
    }
    let old = find(dir).filter(|found| !found.service)?;
    OLD.store(old.pid, Ordering::Relaxed);
    let said = workyd().ok()?.arg("version").output().ok()?;
    let version = String::from_utf8_lossy(&said.stdout).trim().to_string();
    (said.status.success() && !version.is_empty()).then_some(version)
}

/// Ends the workyd that runs and everything in it, and waits until it is gone.
fn stop(dir: &Path) -> Result<(), String> {
    // Another window can have been first. The new one is not to end for that.
    if find(dir).is_some_and(|found| found.pid != OLD.load(Ordering::Relaxed)) {
        return Ok(());
    }
    let mut command = workyd()?;
    command.arg("stop").arg("-config-dir").arg(dir);
    let said = command.output().map_err(|e| unstartable(&command, &e))?;
    if said.status.success() {
        return Ok(());
    }
    let why = String::from_utf8_lossy(&said.stderr).trim().to_string();
    Err(format!("workyd does not stop\n{why}"))
}

/// Does something with the directory of this user's workyd, which can take a
/// while.
async fn with_directory<T: Send + 'static>(
    app: tauri::AppHandle,
    work: impl FnOnce(&Path) -> T + Send + 'static,
) -> Result<T, String> {
    let dir = match std::env::var_os("WORKY_CONFIG_DIR") {
        Some(path) => PathBuf::from(path),
        None => app
            .path()
            .config_dir()
            .map_err(|e| e.to_string())?
            .join("worky"),
    };
    tauri::async_runtime::spawn_blocking(move || work(&dir))
        .await
        .map_err(|e| e.to_string())
}

/// The address and the token of the workyd here.
#[tauri::command]
pub async fn local_connection(app: tauri::AppHandle) -> Result<(String, String), String> {
    let port = std::env::var("WORKY_PORT")
        .ok()
        .and_then(|v| v.parse::<u16>().ok())
        .filter(|port| *port != 0)
        .unwrap_or(7433);
    with_directory(app, move |dir| connection(dir, port)).await?
}

#[tauri::command]
pub async fn brought_daemon(app: tauri::AppHandle) -> Result<Option<String>, String> {
    with_directory(app, brought).await
}

/// The interface has asked the user by then, if anything runs.
#[tauri::command]
pub async fn stop_daemon(app: tauri::AppHandle) -> Result<(), String> {
    with_directory(app, stop).await?
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn a_workyd_says_where_it_is() {
        let dir = Path::new("here");
        let found = Found::read(
            br#"{"pid": 7, "addr": "127.0.0.1:50123", "tokenFile": "else/token", "service": false}"#,
            dir,
        )
        .unwrap();
        assert_eq!(found.addr, "127.0.0.1:50123".parse().unwrap());
        assert_eq!(found.token, Path::new("else/token"));
        assert!(!found.service);
        // One from before that was written down.
        let old = Found::read(br#"{"pid": 7, "addr": "127.0.0.1:7433"}"#, dir).unwrap();
        assert_eq!(old.token, dir.join("token"));
        assert_eq!(old.service, !cfg!(windows));
        for text in ["", "{}", r#"{"addr": ""}"#, r#"{"addr": 7433}"#] {
            assert!(Found::read(text.as_bytes(), dir).is_none(), "{text}");
        }
    }

    #[test]
    fn what_a_crash_left_is_no_workyd() {
        let dir = std::env::temp_dir().join(format!("worky-found-{}", std::process::id()));
        std::fs::create_dir_all(&dir).unwrap();
        assert!(!runs(&dir));
        std::fs::write(dir.join("workyd.json"), r#"{"addr": "127.0.0.1:7433"}"#).unwrap();
        let lock = File::create(dir.join("workyd.lock")).unwrap();
        assert!(find(&dir).is_none());
        lock.lock().unwrap();
        assert!(find(&dir).is_some());
        drop(lock);
        assert!(find(&dir).is_none());
        std::fs::remove_dir_all(&dir).unwrap();
    }

    #[test]
    fn the_log_says_why_it_stopped() {
        let log = r#"time=2026-12-30T09:00:00.000+09:00 level=ERROR msg="workyd stopped" err="load projects: old"
time=2026-12-31T09:00:00.000+09:00 level=INFO msg="workyd listening" addr=127.0.0.1:7433
time=2026-12-31T09:00:01.000+09:00 level=ERROR msg="workyd stopped" err="open C:\\Users\\홍 길동\\token: 액세스가 거부되었습니다."
"#;
        assert_eq!(
            last_error(log).unwrap(),
            r"open C:\Users\홍 길동\token: 액세스가 거부되었습니다."
        );
        assert_eq!(
            last_error("time=x level=ERROR msg=\"workyd stopped\" err=EOF").unwrap(),
            "EOF"
        );
        assert!(last_error("time=x level=INFO msg=\"workyd is stopping\"").is_none());
    }
}
