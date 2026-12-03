use serde::{Deserialize, Serialize};
use std::{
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

use crate::sidecar::Backend;

#[derive(Clone, Copy, PartialEq, Serialize)]
#[serde(rename_all = "camelCase")]
enum Phase {
    Idle,
    Checking,
    Current,
    Available,
    Downloading,
    Ready,
    Waiting,
    Installing,
}

#[derive(Clone, Serialize)]
#[serde(rename_all = "camelCase")]
pub struct UpdateStatus {
    supported: bool,
    phase: Phase,
    version: String,
    auto_install: bool,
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
                    auto_install: false,
                    downloaded: 0,
                    total: 0,
                    error,
                },
                stage: None,
            }),
            helper,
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

    async fn check(&self) -> Result<Reply, String> {
        let result = timeout(
            Duration::from_secs(35),
            self.command(&self.helper, "check").output(),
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

    async fn download(&self, version: &str) -> Result<TempDir, String> {
        fs::create_dir_all(&self.root).map_err(|e| e.to_string())?;
        let stage = tempfile::Builder::new()
            .prefix("download-")
            .tempdir_in(&self.root)
            .map_err(|e| e.to_string())?;
        let mut child = self
            .command(&self.helper, "download")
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
            updater.fail(Phase::Available, "下载的更新包已失效，请重新下载");
            return;
        };
        if let Err(error) = updater.handoff(&path, &version).await {
            backend.resume_after_update_error();
            let stage = updater.state().stage.take();
            drop(stage);
            updater.fail(Phase::Available, error);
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
pub fn update_auto(value: bool, updater: State<'_, Updater>) -> UpdateStatus {
    let mut state = updater.state();
    if !matches!(
        state.status.phase,
        Phase::Waiting | Phase::Installing | Phase::Ready
    ) {
        state.status.auto_install = value;
    }
    state.status.clone()
}

#[tauri::command]
pub fn update_check(app: AppHandle) -> UpdateStatus {
    let updater = app.state::<Updater>();
    let status = {
        let mut state = updater.state();
        if !state.status.supported
            || matches!(
                state.status.phase,
                Phase::Checking
                    | Phase::Downloading
                    | Phase::Ready
                    | Phase::Waiting
                    | Phase::Installing
            )
        {
            return state.status.clone();
        }
        state.status.phase = Phase::Checking;
        state.status.error.clear();
        state.status.version.clear();
        state.status.clone()
    };
    tauri::async_runtime::spawn(async move {
        let updater = app.state::<Updater>();
        match updater.check().await {
            Ok(reply) => {
                let mut current = updater.state();
                current.status.phase = if reply.version.is_empty() {
                    Phase::Current
                } else {
                    Phase::Available
                };
                current.status.version = reply.version;
            }
            Err(error) => updater.fail(Phase::Idle, error),
        }
    });
    status
}

#[tauri::command]
pub fn update_download(app: AppHandle) -> UpdateStatus {
    let updater = app.state::<Updater>();
    let status = {
        let mut state = updater.state();
        if state.status.phase != Phase::Available {
            return state.status.clone();
        }
        state.status.phase = Phase::Downloading;
        state.status.downloaded = 0;
        state.status.total = 0;
        state.status.error.clear();
        state.status.clone()
    };
    let version = status.version.clone();
    tauri::async_runtime::spawn(async move {
        let updater = app.state::<Updater>();
        match updater.download(&version).await {
            Ok(stage) => {
                let auto = {
                    let mut state = updater.state();
                    state.stage = Some(stage);
                    let auto = state.status.auto_install;
                    state.status.phase = if auto { Phase::Waiting } else { Phase::Ready };
                    auto
                };
                if auto {
                    install_when_idle(app);
                }
            }
            Err(error) => updater.fail(Phase::Available, error),
        }
    });
    status
}

#[tauri::command]
pub fn update_install(app: AppHandle) -> UpdateStatus {
    let updater = app.state::<Updater>();
    let status = {
        let mut state = updater.state();
        if state.status.phase != Phase::Ready {
            return state.status.clone();
        }
        state.status.phase = Phase::Waiting;
        state.status.error.clear();
        state.status.clone()
    };
    install_when_idle(app);
    status
}
