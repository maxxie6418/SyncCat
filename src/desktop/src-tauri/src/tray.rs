use std::sync::{
    atomic::{AtomicBool, AtomicU64, Ordering},
    Mutex,
};
use std::time::Duration;

use serde::Deserialize;
use serde_json::{json, Value};
use tauri::{
    menu::MenuBuilder,
    tray::{MouseButton, MouseButtonState, TrayIconBuilder, TrayIconEvent},
    AppHandle, Emitter, Manager, PhysicalPosition, PhysicalSize, Position, Rect, State, WebviewUrl,
    WebviewWindow, WebviewWindowBuilder, WindowEvent,
};

use crate::{reopen_window, restart_engine, set_transfer_paused, sidecar::Backend, CommandResult};

pub(crate) mod indicator;

const LABEL: &str = "tray";
const WIDTH: f64 = 310.0;
const HEIGHT: f64 = 455.0;

#[derive(Default)]
pub struct Tray {
    opening: Mutex<()>,
    destination: Mutex<Option<String>>,
    click_generation: AtomicU64,
    skip_left_release: AtomicBool,
}

pub fn install(app: &AppHandle) -> Result<(), Box<dyn std::error::Error>> {
    let menu = MenuBuilder::new(app)
        .text("open", "打开主窗口")
        .separator()
        .text("pause", "暂停传输")
        .text("resume", "恢复传输")
        .text("restart", "重启服务")
        .separator()
        .text("exit", "退出 SyncCat")
        .build()?;
    TrayIconBuilder::with_id("synccat")
        .icon(app.default_window_icon().ok_or("缺少应用图标")?.clone())
        .tooltip(&app.package_info().name)
        .menu(&menu)
        .show_menu_on_left_click(false)
        .show_menu_on_right_click(true)
        .on_menu_event(|app, event| {
            let app = app.clone();
            tauri::async_runtime::spawn(async move {
                if let Err(error) = run_menu_action(&app, event.id.as_ref()).await {
                    rfd::AsyncMessageDialog::new()
                        .set_title("SyncCat 托盘操作失败")
                        .set_description(error)
                        .set_level(rfd::MessageLevel::Error)
                        .show()
                        .await;
                }
            });
        })
        .on_tray_icon_event(|tray, event| on_icon_event(tray.app_handle(), event))
        .build(app)?;
    indicator::start(app.clone());
    Ok(())
}

fn on_icon_event(app: &AppHandle, event: TrayIconEvent) {
    let tray = app.state::<Tray>();
    match event {
        TrayIconEvent::Click {
            button: MouseButton::Left,
            button_state: MouseButtonState::Down,
            ..
        } => tray.skip_left_release.store(false, Ordering::Relaxed),
        TrayIconEvent::Click {
            button: MouseButton::Left,
            button_state: MouseButtonState::Up,
            position,
            rect,
            ..
        } => {
            if tray.skip_left_release.swap(false, Ordering::Relaxed) {
                return;
            }
            let generation = tray.click_generation.fetch_add(1, Ordering::Relaxed) + 1;
            let app = app.clone();
            // Windows reports the first release before it can report a double-click.
            tauri::async_runtime::spawn(async move {
                tokio::time::sleep(double_click_interval()).await;
                // Build and destroy WebViews outside the native tray callback.
                tauri::async_runtime::spawn_blocking(move || {
                    let tray = app.state::<Tray>();
                    let _opening = tray.opening.lock().unwrap_or_else(|err| err.into_inner());
                    if tray.click_generation.load(Ordering::Relaxed) == generation {
                        if let Err(error) = toggle(&app, position, rect) {
                            eprintln!("无法打开托盘菜单：{error}");
                            reopen_window(&app);
                        }
                    }
                });
            });
        }
        TrayIconEvent::DoubleClick {
            button: MouseButton::Left,
            ..
        } => {
            tray.skip_left_release.store(true, Ordering::Relaxed);
            open_main_from_tray(app);
        }
        TrayIconEvent::Click {
            button: MouseButton::Right,
            button_state: MouseButtonState::Down,
            ..
        } => {
            tray.click_generation.fetch_add(1, Ordering::Relaxed);
        }
        _ => {}
    }
}

fn double_click_interval() -> Duration {
    #[cfg(windows)]
    return Duration::from_millis(u64::from(unsafe {
        windows_sys::Win32::UI::Input::KeyboardAndMouse::GetDoubleClickTime()
    }));

    #[cfg(not(windows))]
    Duration::ZERO
}

fn open_main_from_tray(app: &AppHandle) {
    app.state::<Tray>()
        .click_generation
        .fetch_add(1, Ordering::Relaxed);
    let app = app.clone();
    tauri::async_runtime::spawn_blocking(move || {
        let tray = app.state::<Tray>();
        let _opening = tray.opening.lock().unwrap_or_else(|err| err.into_inner());
        if let Some(popup) = app.get_webview_window(LABEL) {
            let _ = popup.destroy();
        }
        reopen_window(&app);
    });
}

async fn run_menu_action(app: &AppHandle, action: &str) -> CommandResult {
    match action {
        "open" => open_main_from_tray(app),
        "pause" => return set_transfer_paused(true, app.state()).await,
        "resume" => return set_transfer_paused(false, app.state()).await,
        "restart" => {
            if confirm("重启同步服务？", "传输会短暂停止，服务启动后重新连接设备。").await
            {
                return restart_engine(app.state()).await;
            }
        }
        "exit" => {
            if confirm(
                "退出 SyncCat",
                "退出后，所有加密笔记将锁定，未保存的笔记和文件草稿将丢失，本机后台同步会停止。重新打开 SyncCat 后继续同步。",
            )
            .await
            {
                app.exit(0);
            }
        }
        _ => {}
    }
    Ok(Value::Null)
}

async fn confirm(title: &str, description: &str) -> bool {
    rfd::AsyncMessageDialog::new()
        .set_title(title)
        .set_description(description)
        .set_buttons(rfd::MessageButtons::YesNo)
        .show()
        .await
        == rfd::MessageDialogResult::Yes
}

fn toggle(app: &AppHandle, click: PhysicalPosition<f64>, rect: Rect) -> tauri::Result<()> {
    if let Some(window) = app.get_webview_window(LABEL) {
        return window.destroy();
    }
    let monitor = match app.monitor_from_point(click.x, click.y)? {
        Some(monitor) => Some(monitor),
        None => app.primary_monitor()?,
    };
    let window = WebviewWindowBuilder::new(app, LABEL, WebviewUrl::App("tray.html".into()))
        .title("SyncCat 托盘菜单")
        .inner_size(WIDTH, HEIGHT)
        .visible(false)
        .focused(false)
        .decorations(false)
        .resizable(false)
        .always_on_top(true)
        .skip_taskbar(true)
        .build()?;
    let result = (|| {
        if let Some(monitor) = monitor {
            let scale = monitor.scale_factor();
            let work = monitor.work_area();
            let origin = rect.position.to_physical::<f64>(scale);
            let icon = rect.size.to_physical::<f64>(scale);
            let size = PhysicalSize::new(
                ((WIDTH * scale).round() as u32).min(work.size.width),
                ((HEIGHT * scale).round() as u32).min(work.size.height),
            );
            let (left, top) = (f64::from(work.position.x), f64::from(work.position.y));
            let right = left + f64::from(work.size.width);
            let bottom = top + f64::from(work.size.height);
            let gap = 6.0 * scale;
            let width = f64::from(size.width);
            let height = f64::from(size.height);
            let (mut x, mut y) = (origin.x + icon.width - width, origin.y - gap - height);
            if origin.y + icon.height <= top + gap {
                y = top + gap;
            } else if origin.x + icon.width <= left + gap {
                x = left + gap;
            } else if origin.x >= right - gap {
                x = right - gap - width;
            }
            let position = PhysicalPosition::new(
                x.clamp(left, right - width).round() as i32,
                y.clamp(top, bottom - height).round() as i32,
            );
            window.set_position(Position::Physical(position))?;
            window.set_size(size)?;
            // Windows positions the outer frame, including invisible borders.
            // Measure on the target monitor so its DPI determines the offset.
            #[cfg(windows)]
            {
                let inner = window.inner_position()?;
                let outer = window.outer_position()?;
                if inner != position {
                    window.set_position(PhysicalPosition::new(
                        position.x - (inner.x - outer.x),
                        position.y - (inner.y - outer.y),
                    ))?;
                }
            }
        }
        let popup = window.clone();
        let took_focus = AtomicBool::new(false);
        window.on_window_event(move |event| match event {
            WindowEvent::Focused(true) => took_focus.store(true, Ordering::Relaxed),
            WindowEvent::Focused(false) if took_focus.swap(false, Ordering::Relaxed) => {
                let _ = popup.destroy();
            }
            _ => {}
        });
        window.show()?;
        window.set_focus()
    })();
    if result.is_err() {
        let _ = window.destroy();
    }
    result
}

#[tauri::command]
pub async fn tray_state(window: WebviewWindow, backend: State<'_, Backend>) -> CommandResult {
    check_window(&window)?;
    backend.request(json!({"action":"tray_state"})).await
}

#[derive(Deserialize)]
#[serde(tag = "action", rename_all = "snake_case")]
pub enum TrayAction {
    Dismiss,
    Open { space: Option<String> },
    Pause { paused: bool },
}

#[tauri::command]
pub async fn tray_action(
    window: WebviewWindow,
    app: AppHandle,
    action: TrayAction,
) -> CommandResult {
    check_window(&window)?;
    match action {
        TrayAction::Dismiss => window.destroy().map_err(|error| error.to_string())?,
        TrayAction::Open { space } => {
            if let Some(space) = space {
                let state = app.state::<Tray>();
                *state
                    .destination
                    .lock()
                    .unwrap_or_else(|err| err.into_inner()) = Some(space);
                let _ = app.emit_to("main", "tray-open-space", ());
            }
            let _ = window.destroy();
            reopen_window(&app);
        }
        TrayAction::Pause { paused } => {
            return set_transfer_paused(paused, app.state()).await;
        }
    }
    Ok(Value::Null)
}

#[tauri::command]
pub fn take_tray_destination(window: WebviewWindow, tray: State<'_, Tray>) -> Option<String> {
    if window.label() != "main" {
        return None;
    }
    tray.destination
        .lock()
        .ok()
        .and_then(|mut space| space.take())
}

fn check_window(window: &WebviewWindow) -> Result<(), String> {
    if window.label() == LABEL {
        Ok(())
    } else {
        Err("此操作仅可从系统托盘执行。".into())
    }
}
