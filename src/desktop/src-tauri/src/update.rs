use serde::{Deserialize, Serialize};
use std::{
    ffi::OsStr,
    fs,
    path::{Path, PathBuf},
    process::Stdio,
    sync::Mutex,
    time::Duration,
};
use tauri::{AppHandle, Manager, State};
use tempfile::TempDir;
use tokio::{
    io::{AsyncBufReadExt, BufReader},
    process::Command,
    time::{sleep, timeout},
};

use crate::{sidecar::Backend, update_credentials as credentials};

#[derive(Clone, Copy, PartialEq, Serialize)]
#[serde(rename_all = "camelCase")]
enum Phase {
    Idle,
    Checking,
    Current,
    Downloading,
    Waiting,
    Installing,
}

#[derive(Clone, Serialize)]
#[serde(rename_all = "camelCase")]
pub struct UpdateStatus {
    supported: bool,
    phase: Phase,
    version: String,
    downloaded: u64,
    total: u64,
    error: String,
}

#[derive(Default, Deserialize)]
#[serde(default)]
struct Reply {
    version: String,
    downloaded: u64,
    total: u64,
    ready: bool,
    error: String,
}

struct UpdateState {
    status: UpdateStatus,
    stage: Option<TempDir>,
}

pub struct Updater {
    helper: PathBuf,
    root: PathBuf,
    kind: &'static str,
    state: Mutex<UpdateState>,
    credential_edit: tokio::sync::Mutex<()>,
}

impl Updater {
    pub fn new(bin_dir: &Path, data_dir: &Path) -> Self {
        let helper = bin_dir.join(format!("synccat-updater{}", std::env::consts::EXE_SUFFIX));
        let root = data_dir.join("updates");
        let kind = if bin_dir.join(".synccat-installed").is_file() {
            "installer"
        } else {
            "portable"
        };
        let previous = root.join("result.json");
        let error = fs::read(&previous)
            .ok()
            .and_then(|raw| serde_json::from_slice::<Reply>(&raw).ok())
            .map_or_else(String::new, |reply| reply.error);
        let _ = fs::remove_file(previous);
        Self {
            root,
            kind,
            state: Mutex::new(UpdateState {
                status: UpdateStatus {
                    supported: cfg!(all(target_os = "windows", target_arch = "x86_64"))
                        && helper.is_file(),
                    phase: Phase::Idle,
                    version: String::new(),
                    downloaded: 0,
                    total: 0,
                    error,
                },
                stage: None,
            }),
            helper,
            credential_edit: tokio::sync::Mutex::new(()),
        }
    }

    fn state(&self) -> std::sync::MutexGuard<'_, UpdateState> {
        self.state.lock().unwrap_or_else(|error| error.into_inner())
    }

    fn fail(&self, phase: Phase, error: impl Into<String>) {
        let mut state = self.state();
        state.status.phase = phase;
        state.status.error = error.into();
    }

    fn command(&self, exe: &Path, action: &str) -> Command {
        let mut command = Command::new(exe);
        command
            .arg(action)
            .arg("--kind")
            .arg(self.kind)
            .stdin(Stdio::null())
            .stdout(Stdio::piped())
            .stderr(Stdio::null())
            .kill_on_drop(true);
        #[cfg(windows)]
        command.creation_flags(windows_sys::Win32::System::Threading::CREATE_NO_WINDOW);
        command
    }

    fn release_command(&self, action: &str, token: Option<&OsStr>) -> Command {
        let mut command = self.command(&self.helper, action);
        if let Some(token) = token {
            command.env(credentials::UPDATE_TOKEN, token);
        }
        command
    }

    async fn check(&self, action: &str, token: Option<&OsStr>) -> Result<Reply, String> {
        let result = timeout(
            Duration::from_secs(35),
            self.release_command(action, token).output(),
        )
        .await
        .map_err(|_| "检查更新超时".to_owned())?
        .map_err(|_| "无法启动更新程序".to_owned())?;
        let reply = serde_json::from_slice::<Reply>(&result.stdout)
            .map_err(|_| "无法读取更新检查结果".to_owned())?;
        if result.status.success() {
            Ok(reply)
        } else if reply.error.is_empty() {
            Err("检查更新失败".into())
        } else {
            Err(reply.error)
        }
    }

    async fn download(&self, version: &str, token: Option<&OsStr>) -> Result<TempDir, String> {
        fs::create_dir_all(&self.root).map_err(|e| e.to_string())?;
        let stage = tempfile::Builder::new()
            .prefix("download-")
            .tempdir_in(&self.root)
            .map_err(|e| e.to_string())?;
        let mut child = self
            .release_command("download", token)
            .arg("--version")
            .arg(version)
            .arg("--stage")
            .arg(stage.path())
            .spawn()
            .map_err(|_| "无法启动更新下载".to_owned())?;
        let stdout = child.stdout.take().ok_or("无法读取更新下载进度")?;
        let mut lines = BufReader::new(stdout).lines();
        let mut error = String::new();
        while let Some(line) = lines.next_line().await.map_err(|e| e.to_string())? {
            let report =
                serde_json::from_str::<Reply>(&line).map_err(|_| "更新下载进度异常".to_owned())?;
            if !report.error.is_empty() {
                error = report.error;
            } else {
                let mut state = self.state();
                state.status.downloaded = report.downloaded.min(report.total);
                state.status.total = report.total;
            }
        }
        if !child.wait().await.map_err(|e| e.to_string())?.success() {
            return Err(if error.is_empty() {
                "下载更新失败".into()
            } else {
                error
            });
        }
        Ok(stage)
    }

    async fn handoff(&self, stage: &Path, version: &str) -> Result<(), String> {
        // This copy runs outside the application directory while all installed
        // binaries are replaced.
        let runner = self.root.join("update-runner.exe");
        fs::copy(&self.helper, &runner).map_err(|_| "无法暂存独立更新程序".to_owned())?;
        let exe = std::env::current_exe().map_err(|e| e.to_string())?;
        let mut child = self
            .command(&runner, "apply")
            .arg("--version")
            .arg(version)
            .arg("--stage")
            .arg(stage)
            .arg("--app")
            .arg(exe)
            .arg("--pid")
            .arg(std::process::id().to_string())
            .kill_on_drop(false)
            .spawn()
            .map_err(|_| "无法启动安装进程".to_owned())?;
        let stdout = child.stdout.take().ok_or("无法读取安装程序响应")?;
        let mut lines = BufReader::new(stdout).lines();
        let handshake = timeout(Duration::from_secs(30), lines.next_line()).await;
        if let Ok(Ok(Some(line))) = handshake {
            if let Ok(reply) = serde_json::from_str::<Reply>(&line) {
                if reply.ready {
                    return Ok(());
                }
                if !reply.error.is_empty() {
                    return Err(reply.error);
                }
            }
        }
        let _ = child.start_kill();
        Err("安装程序未就绪，当前版本可以继续使用".into())
    }
}

fn install_when_idle(app: AppHandle) {
    tauri::async_runtime::spawn(async move {
        let updater = app.state::<Updater>();
        let backend = app.state::<Backend>();
        loop {
            match backend.prepare_update().await {
                Ok(true) => break,
                Ok(false) => {}
                Err(error) => {
                    updater.state().status.error = error;
                }
            }
            sleep(Duration::from_secs(3)).await;
        }
        let (path, version) = {
            let mut current = updater.state();
            current.status.phase = Phase::Installing;
            current.status.error.clear();
            (
                current.stage.as_ref().map(|dir| dir.path().to_owned()),
                current.status.version.clone(),
            )
        };
        let Some(path) = path else {
            backend.resume_after_update_error();
            updater.fail(Phase::Idle, "下载的更新包已失效，请重新下载");
            return;
        };
        if let Err(error) = updater.handoff(&path, &version).await {
            backend.resume_after_update_error();
            let stage = updater.state().stage.take();
            drop(stage);
            updater.fail(Phase::Idle, error);
            return;
        }
        if let Some(stage) = updater.state().stage.take() {
            let _ = stage.keep();
        }
        app.exit(0);
    });
}

#[tauri::command]
pub fn update_status(updater: State<'_, Updater>) -> UpdateStatus {
    updater.state().status.clone()
}

#[tauri::command]
pub fn update_credential_status() -> Result<credentials::Source, String> {
    credentials::source()
}

#[tauri::command]
pub async fn update_credential_save(
    updater: State<'_, Updater>,
    token: String,
) -> Result<credentials::Source, String> {
    if !updater.state().status.supported {
        return Err("当前环境未接入桌面更新".into());
    }
    let token = credentials::validate(&token)?;
    let _edit = updater.credential_edit.lock().await;
    updater
        .check("check-credential", Some(OsStr::new(token)))
        .await?;
    credentials::persist(token)?;
    updater.state().status.error.clear();
    Ok(credentials::Source::Saved)
}

#[tauri::command]
pub async fn update_credential_clear(
    updater: State<'_, Updater>,
) -> Result<credentials::Source, String> {
    let _edit = updater.credential_edit.lock().await;
    credentials::clear()?;
    updater.state().status.error.clear();
    credentials::source()
}

#[tauri::command]
pub fn update_start(app: AppHandle) -> UpdateStatus {
    let updater = app.state::<Updater>();
    let status = {
        let mut state = updater.state();
        if !state.status.supported || !matches!(state.status.phase, Phase::Idle | Phase::Current) {
            return state.status.clone();
        }
        state.status.phase = Phase::Checking;
        state.status.error.clear();
        state.status.version.clear();
        state.status.downloaded = 0;
        state.status.total = 0;
        state.status.clone()
    };
    tauri::async_runtime::spawn(async move {
        let updater = app.state::<Updater>();
        let token = match credentials::token() {
            Ok(token) => token,
            Err(error) => {
                updater.fail(Phase::Idle, error);
                return;
            }
        };
        let version = match updater.check("check", token.as_deref()).await {
            Ok(reply) if reply.version.is_empty() => {
                updater.state().status.phase = Phase::Current;
                return;
            }
            Ok(reply) => reply.version,
            Err(error) => {
                updater.fail(Phase::Idle, error);
                return;
            }
        };
        {
            let mut state = updater.state();
            state.status.version.clone_from(&version);
            state.status.phase = Phase::Downloading;
        }
        match updater.download(&version, token.as_deref()).await {
            Ok(stage) => {
                {
                    let mut state = updater.state();
                    state.stage = Some(stage);
                    state.status.phase = Phase::Waiting;
                }
                install_when_idle(app);
            }
            Err(error) => updater.fail(Phase::Idle, error),
        }
    });
    status
}
