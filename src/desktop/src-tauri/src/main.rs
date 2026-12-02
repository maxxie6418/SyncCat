#![windows_subsystem = "windows"]

mod sidecar;

use serde_json::{json, Value};
use sidecar::Backend;
use std::{path::PathBuf, sync::Mutex};
use tauri::{
    menu::{Menu, MenuItem},
    tray::{MouseButton, MouseButtonState, TrayIconBuilder, TrayIconEvent},
    AppHandle, Manager, RunEvent, State, WebviewWindow, WebviewWindowBuilder,
};

type CommandResult = Result<Value, String>;

#[tauri::command]
async fn snapshot(backend: State<'_, Backend>) -> CommandResult {
    backend.request(json!({"action":"snapshot"})).await
}

#[tauri::command]
async fn add_space(window: WebviewWindow, backend: State<'_, Backend>) -> CommandResult {
    let picked = rfd::AsyncFileDialog::new()
        .set_parent(&window)
        .set_title("选择同步空间的本机目录")
        .pick_folder()
        .await;
    let Some(folder) = picked else {
        return Ok(Value::Null);
    };
    let path = folder.path().to_str().ok_or("目录路径无法表示为 UTF-8")?;
    backend
        .request(json!({"action":"add_space","path":path}))
        .await
}

#[tauri::command]
async fn rename_space(id: String, label: String, backend: State<'_, Backend>) -> CommandResult {
    backend
        .request(json!({"action":"rename_space","id":id,"label":label}))
        .await
}

#[tauri::command]
async fn remove_space(id: String, backend: State<'_, Backend>) -> CommandResult {
    backend
        .request(json!({"action":"remove_space","id":id}))
        .await
}

#[tauri::command]
async fn set_paused(id: String, paused: bool, backend: State<'_, Backend>) -> CommandResult {
    backend
        .request(json!({"action":"set_paused","id":id,"paused":paused}))
        .await
}

#[tauri::command]
async fn scan(id: String, backend: State<'_, Backend>) -> CommandResult {
    backend.request(json!({"action":"scan","id":id})).await
}

#[tauri::command]
async fn open_space(id: String, backend: State<'_, Backend>) -> CommandResult {
    let result = backend
        .request(json!({"action":"space_path","id":id}))
        .await?;
    let path = PathBuf::from(result.as_str().ok_or("空间路径格式有误")?);
    if !path.is_absolute() || !path.is_dir() {
        return Err("空间目录当前不可用".into());
    }
    tauri::async_runtime::spawn_blocking(move || open::that_detached(path))
        .await
        .map_err(|err| err.to_string())?
        .map_err(|err| format!("无法打开本机目录：{err}"))?;
    Ok(Value::Null)
}

#[tauri::command]
async fn restart_engine(backend: State<'_, Backend>) -> CommandResult {
    backend.request(json!({"action":"restart_engine"})).await
}

// Building a WebView from a Windows tray callback can deadlock WebView2.
// Serialize concurrent tray and second-instance requests on a worker.
fn reopen_window(app: &AppHandle) {
    let app = app.clone();
    tauri::async_runtime::spawn_blocking(move || {
        let opening = app.state::<Mutex<()>>();
        let _guard = opening.lock().unwrap_or_else(|poison| poison.into_inner());
        let result = (|| -> tauri::Result<()> {
            if let Some(window) = app.get_webview_window("main") {
                window.show()?;
                window.unminimize()?;
                return window.set_focus();
            }
            WebviewWindowBuilder::from_config(&app, &app.config().app.windows[0])?.build()?;
            Ok(())
        })();
        if let Err(err) = result {
            eprintln!("无法打开主窗口：{err}");
        }
    });
}

fn main() {
    tauri::Builder::default()
        .plugin(tauri_plugin_single_instance::init(|app, _, _| {
            reopen_window(app)
        }))
        .manage(Mutex::new(()))
        .invoke_handler(tauri::generate_handler![
            snapshot,
            add_space,
            rename_space,
            remove_space,
            set_paused,
            scan,
            open_space,
            restart_engine
        ])
        .setup(|app| {
            let exe = std::env::current_exe()?;
            let bin_dir = exe.parent().ok_or("无法定位桌面程序目录")?.to_owned();
            let data_dir = match std::env::var_os("SYNCCAT_DATA_DIR") {
                Some(path) => PathBuf::from(path),
                None => app.path().app_data_dir()?,
            };
            app.manage(Backend::new(bin_dir, data_dir));
            let show = MenuItem::with_id(app, "open", "打开 SyncCat", true, None::<&str>)?;
            let quit = MenuItem::with_id(app, "exit", "退出 SyncCat", true, None::<&str>)?;
            let menu = Menu::with_items(app, &[&show, &quit])?;
            TrayIconBuilder::with_id("synccat")
                .icon(app.default_window_icon().ok_or("缺少应用图标")?.clone())
                .tooltip("SyncCat")
                .menu(&menu)
                .show_menu_on_left_click(false)
                .on_menu_event(|app, event| match event.id.as_ref() {
                    "open" => reopen_window(app),
                    "exit" => app.exit(0),
                    _ => {}
                })
                .on_tray_icon_event(|tray, event| {
                    if matches!(
                        event,
                        TrayIconEvent::Click {
                            button: MouseButton::Left,
                            button_state: MouseButtonState::Up,
                            ..
                        }
                    ) {
                        reopen_window(tray.app_handle());
                    }
                })
                .build(app)?;
            WebviewWindowBuilder::from_config(app, &app.config().app.windows[0])?.build()?;
            Ok(())
        })
        .build(tauri::generate_context!())
        .expect("SyncCat 桌面启动失败")
        .run(|app, event| match event {
            // Native close destroys the last window and its WebView. Only the
            // implicit last-window exit is vetoed so the tray and agent survive.
            RunEvent::ExitRequested {
                code: None, api, ..
            } => api.prevent_exit(),
            RunEvent::Exit => {
                if let Some(backend) = app.try_state::<Backend>() {
                    tauri::async_runtime::block_on(backend.shutdown());
                }
            }
            #[cfg(target_os = "macos")]
            RunEvent::Reopen { .. } => reopen_window(app),
            _ => {}
        });
}
