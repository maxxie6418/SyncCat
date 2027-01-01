#![windows_subsystem = "windows"]

mod invite_folder;
mod notes;
mod observation;
mod sidecar;
#[cfg(windows)]
mod taskbar;
mod tray;
mod update;
mod update_credentials;

use serde::{Deserialize, Serialize};
use serde_json::{json, Value};
use sidecar::Backend;
use std::{path::PathBuf, sync::Mutex};
use tauri::{
    AppHandle, Emitter, Manager, RunEvent, State, WebviewWindow, WebviewWindowBuilder,
};
#[cfg(windows)]
use tauri_plugin_autostart::ManagerExt;
use tauri_plugin_deep_link::DeepLinkExt;

type CommandResult = Result<Value, String>;
const START_IN_TRAY: &str = "--start-in-tray";

#[tauri::command]
fn autostart_status(app: AppHandle) -> Result<Option<bool>, String> {
    #[cfg(windows)]
    return app
        .autolaunch()
        .is_enabled()
        .map(Some)
        .map_err(|error| error.to_string());
    #[cfg(not(windows))]
    {
        let _ = app;
        Ok(None)
    }
}

#[tauri::command]
fn set_autostart(app: AppHandle, enabled: bool) -> Result<Option<bool>, String> {
    #[cfg(windows)]
    {
        let autostart = app.autolaunch();
        if enabled {
            autostart.enable()
        } else {
            autostart.disable()
        }
        .map_err(|_| "无法修改 Windows 自启动设置".to_owned())?;
    }
    #[cfg(not(windows))]
    let _ = enabled;
    autostart_status(app)
}

#[tauri::command]
async fn snapshot(probe_peers: Option<bool>, backend: State<'_, Backend>) -> CommandResult {
    backend
        .request(json!({"action":"snapshot","probePeers":probe_peers.unwrap_or(false)}))
        .await
}

#[tauri::command]
async fn set_transfer_paused(paused: bool, backend: State<'_, Backend>) -> CommandResult {
    backend
        .request(json!({"action":"set_transfer_paused","paused":paused}))
        .await
}

#[derive(Deserialize, Serialize)]
#[serde(rename_all = "camelCase")]
struct RateLimits {
    max_send_kbps: u32,
    max_recv_kbps: u32,
}

#[tauri::command]
async fn transfer_limits(
    device_id: Option<String>,
    limits: Option<RateLimits>,
    backend: State<'_, Backend>,
) -> CommandResult {
    backend
        .request(json!({"action":"transfer_limits","deviceId":device_id,"limits":limits}))
        .await
}

#[tauri::command]
async fn tailnet_status(backend: State<'_, Backend>) -> CommandResult {
    backend.request(json!({"action":"tailnet_status"})).await
}

#[tauri::command]
async fn tailnet_change(enabled: bool, backend: State<'_, Backend>) -> CommandResult {
    backend
        .request(json!({"action":"tailnet_change","enabled":enabled}))
        .await
}

#[tauri::command]
async fn tailnet_logout(backend: State<'_, Backend>) -> CommandResult {
    backend.request(json!({"action":"tailnet_logout"})).await
}

#[derive(Default)]
struct ExportPicker(tokio::sync::Mutex<Option<String>>);

#[tauri::command]
async fn replica_key(id: String, device_id: String, op: String, window: WebviewWindow, backend: State<'_, Backend>) -> Result<bool, String> {
    if window.label() != "main" || !matches!(op.as_str(), "share" | "export" | "verify") {
        return Err("只能在桌面主窗口管理恢复文件。".into());
    }
    let picker = rfd::AsyncFileDialog::new().set_parent(&window).add_filter("SyncCat 恢复凭据", &["json"]);
    let file = if op == "verify" {
        picker.set_title("核对离线恢复文件").pick_file().await
    } else {
        picker.set_title("保存明文恢复凭据，请选择同步空间之外的安全位置")
            .set_file_name("SyncCat-recovery.json").save_file().await
    };
    let Some(file) = file else { return Ok(false) };
    if !window.is_visible().unwrap_or(false) { return Ok(false); }
    let result = backend.request(json!({"action":"replica_key","sub":op,"id":id,"deviceId":device_id,"path":file.path()})).await?;
    Ok(result == Value::Bool(true))
}

#[tauri::command]
async fn cloud(mut request: Value, window: WebviewWindow, backend: State<'_, Backend>) -> CommandResult {
    if window.label() != "main" {
        return Err("只能从桌面主窗口管理网盘。".into());
    }
    // Keep picker paths and polling tokens out of front-end control.
    let fields = request.as_object_mut().ok_or("无效的网盘请求")?;
    fields.retain(|key, _| matches!(key.as_str(),
        "action" | "id" | "name" | "kind" | "url" | "user" | "password" |
        "clientId" | "clientSecret" | "path" | "folder" | "size" | "modified" |
        "objectId" | "task" | "overwrite" | "accountRevision"));
    match request["action"].as_str() {
        Some(action @ ("upload" | "download")) => {
            let dialog = rfd::AsyncFileDialog::new().set_parent(&window);
            let file = if action == "download" {
                dialog.set_title("选择下载目录（同步空间内的更改会继续同步）").pick_folder().await
            } else if request["folder"] == true {
                dialog.set_title("选择要上传的文件夹").pick_folder().await
            } else {
                dialog.set_title("选择要上传的文件").pick_file().await
            };
            let Some(file) = file else { return Ok(Value::Bool(false)) };
            if !window.is_visible().unwrap_or(false) { return Ok(Value::Bool(false)); }
            request["local"] = json!(file.path());
        }
        Some("poll") | None => return Err("无效的网盘操作".into()),
        _ => {}
    }
    loop {
        let reply = backend.request(json!({"action":"cloud", "cloud":request})).await?;
        let Some(task) = reply["pending"].as_str() else { return Ok(reply) };
        tokio::time::sleep(std::time::Duration::from_millis(160)).await;
        request = json!({"action":"poll", "task":task});
    }
}

#[tauri::command]
async fn local_recovery(mut request: Value, window: WebviewWindow, backend: State<'_, Backend>) -> CommandResult {
    if window.label() != "main" {
        return Err("只能从桌面主窗口访问本机归档。".into());
    }
    let fields = request.as_object_mut().ok_or("无效的恢复请求")?;
    fields.retain(|key, _| matches!(key.as_str(),
        "action" | "space" | "path" | "id" | "revision" | "target" | "keep" | "review" | "items"));
    let zip = request["action"] == "export_conflicts";
    if !zip && request["action"] != "export" {
        if request["action"] == "poll" { return Err("无效的恢复操作".into()); }
        loop {
            let reply = backend.request(json!({"action":"local_recovery", "recovery":request})).await?;
            let Some(tag) = reply["pending"].as_str() else { return Ok(reply) };
            tokio::time::sleep(std::time::Duration::from_millis(250)).await;
            request = json!({"action":"poll", "tag":tag});
        }
    }
    let mut dialog = rfd::AsyncFileDialog::new().set_parent(&window).set_title("导出所选版本到新文件");
    if zip {
        dialog = dialog.set_file_name("SyncCat-conflicts.zip");
    } else if let Some(name) = request["path"].as_str().and_then(|p| p.rsplit('/').next()) {
        if !name.is_empty() && !name.contains([':', '\\']) && name != ".." && name != "." {
            dialog = dialog.set_file_name(name);
        }
    }
    let Some(file) = dialog.save_file().await else { return Ok(Value::Bool(false)) };
    if !window.is_visible().unwrap_or(false) { return Ok(Value::Bool(false)); }
    static NEXT: std::sync::atomic::AtomicU64 = std::sync::atomic::AtomicU64::new(1);
    let tag = format!("recovery-{}", NEXT.fetch_add(1, std::sync::atomic::Ordering::Relaxed));
    request["destination"] = json!(file.path());
    request["tag"] = json!(tag);
    backend.request(json!({"action":"local_recovery", "recovery":request})).await?;
    wait_for_export(&window, &backend, &tag).await?;
    Ok(Value::Bool(true))
}

#[tauri::command]
async fn sharing(
    request: Value,
    window: WebviewWindow,
    backend: State<'_, Backend>,
) -> CommandResult {
    if window.label() != "main" {
        return Err("只能从桌面主窗口管理共享。".into());
    }
    let op = request["op"].as_str().ok_or("无效的共享操作。")?;
    if !matches!(
        op,
        "status"
            | "node-role"
            | "node-tunnel"
            | "login"
            | "logout"
            | "open"
            | "retry"
            | "drop-pending"
            | "directories"
            | "local-directories"
            | "files"
            | "share"
            | "revoke"
            | "ai"
            | "invite"
            | "unbind"
            | "restore"
            | "purge"
            | "empty"
            | "tunnel"
            | "reset"
    ) {
        return Err("不支持的共享操作。".into());
    }
    let authorize = op == "node-tunnel" && request["tunnel"]["op"] == "authorize";
    let mut result = backend
        .request(json!({"action":"sharing", "sharing":request}))
        .await?;
    if op == "open" {
        let target = PathBuf::from(result.as_str().ok_or("本机 AI 区暂不可用。")?);
        if !target.is_absolute()
            || !target.is_dir()
            || target.file_name() != Some(std::ffi::OsStr::new("AI 区"))
        {
            return Err("本机 AI 区路径无效。".into());
        }
        tauri::async_runtime::spawn_blocking(move || open::that_detached(target))
            .await
            .map_err(|_| "无法打开 AI 区。")?
            .map_err(|_| "无法打开 AI 区。")?;
        return Ok(Value::Null);
    }
    if authorize {
        let target = tauri::Url::parse(result["tunnel"]["url"].as_str().ok_or("授权入口不可用。")?)
            .map_err(|_| "授权地址无效。")?;
        if target.scheme() != "https"
            || target.host_str() != Some("dash.cloudflare.com")
            || target.path() != "/oauth2/auth"
            || !target.username().is_empty()
            || target.password().is_some()
            || target.port().is_some()
        {
            return Err("请核对 Cloudflare 官方授权入口。".into());
        }
        tauri::async_runtime::spawn_blocking(move || open::that_detached(target.as_str()))
            .await
            .map_err(|_| "无法打开系统浏览器。")?
            .map_err(|_| "无法打开系统浏览器。")?;
        result["tunnel"]["url"] = Value::Null;
    }
    Ok(result)
}

#[tauri::command]
async fn private_note(note: Value, window: WebviewWindow, backend: State<'_, Backend>) -> CommandResult {
    if window.label() != "main" {
        return Err("只允许桌面主窗口使用笔记。".into());
    }
    window.state::<notes::Notes>().request(&backend, note).await
}

#[tauri::command]
async fn local_file(request: Value, backend: State<'_, Backend>, picker: State<'_, ExportPicker>) -> CommandResult {
    // Only the native save picker below may choose an export destination.
    if !matches!(request["action"].as_str(), Some("list" | "info" | "availability" | "preview" | "save" | "export_cancel")) {
        return Err("不支持的文件操作。".into());
    }
    if request["action"] == "export_cancel" {
        let mut pending = picker.0.lock().await;
        if pending.is_some() && pending.as_deref() == request["tag"].as_str() {
            *pending = None;
            return Ok(Value::Null);
        }
    }
    backend.request(json!({"action":"local_file","file":request})).await
}

#[tauri::command]
async fn space_ignores(id: String, previous: Option<Vec<String>>, rules: Option<Vec<String>>, backend: State<'_, Backend>) -> CommandResult {
    backend.request(json!({"action":"space_ignores","id": id,"previousIgnore":previous,"ignore":rules})).await
}

#[tauri::command]
async fn space_version_settings(id: String, settings: Option<Value>, backend: State<'_, Backend>) -> CommandResult {
    backend.request(json!({"action":"space_version_settings","id":id,"versionSettings":settings})).await
}

#[tauri::command]
async fn open_location(space: String, path: String, directory: bool, backend: State<'_, Backend>) -> CommandResult {
    let action = if directory { "open_directory" } else { "open_file" };
    let result = backend.request(json!({"action":"local_file","file":{"action":action,"space":space,"path":path}})).await?;
    let target = PathBuf::from(result.as_str().ok_or("本机路径格式有误")?);
    if !target.is_absolute() || (directory && !target.is_dir()) || (!directory && !target.is_file()) {
        return Err("本机路径当前不可用".into());
    }
    tauri::async_runtime::spawn_blocking(move || open::that_detached(target))
        .await.map_err(|err| err.to_string())?
        .map_err(|err| format!("无法在系统中打开：{err}"))?;
    Ok(Value::Null)
}

#[tauri::command]
async fn export_local_file(space: String, path: String, tag: String, window: WebviewWindow, backend: State<'_, Backend>, picker: State<'_, ExportPicker>) -> Result<bool, String> {
    let name = path.rsplit('/').next().ok_or("文件名无效")?;
    {
        let mut pending = picker.0.lock().await;
        if pending.is_some() {
            return Err("请先完成当前导出位置的选择。".into());
        }
        *pending = Some(tag.clone());
    }
    let target = rfd::AsyncFileDialog::new()
        .set_parent(&window)
        .set_title("导出所选文件")
        .set_file_name(name)
        .save_file()
        .await;
    {
        // A disconnect can unmount the editor while the native dialog is still open.
        // Serialize cancellation with the handoff to the Go worker.
        let mut pending = picker.0.lock().await;
        if pending.as_deref() != Some(&tag) {
            return Ok(false);
        }
        *pending = None;
        let Some(target) = target else { return Ok(false) };
        if !window.is_visible().unwrap_or(false) {
            return Ok(false);
        }
        backend.request(json!({"action":"local_file","file":{
            "action":"export","space":space,"path":path,"target":target.path(),"tag":tag
        }})).await?;
    }
    wait_for_export(&window, &backend, &tag).await
}

async fn wait_for_export(window: &WebviewWindow, backend: &Backend, tag: &str) -> Result<bool, String> {
    // Each status exchange releases the sidecar mutex before we sleep. The native
    // window can disappear without a final JS callback when closing to the tray.
    loop {
        let closing = !window.is_visible().unwrap_or(false);
        let action = if closing { "export_cancel" } else { "export_status" };
        let status = backend.request(json!({"action":"local_file","file":{"action":action,"tag":tag}})).await?;
        match status.as_str() {
            Some("done") => return Ok(true),
            Some("cancelled" | "cancelling") => return Ok(false),
            Some("running") => tokio::time::sleep(std::time::Duration::from_millis(400)).await,
            _ => return Err("无法确认文件导出状态。".into()),
        }
    }
}

#[tauri::command]
async fn activity_query(query: Value, backend: State<'_, Backend>) -> CommandResult {
    backend.request(json!({"action":"activity_query","activity":query})).await
}

#[tauri::command]
async fn activity_queue(remote: Option<bool>, backend: State<'_, Backend>) -> CommandResult {
    backend.request(json!({"action":"activity_queue","enabled":remote})).await
}

#[tauri::command]
async fn activity_conflicts(backend: State<'_, Backend>) -> CommandResult {
    backend.request(json!({"action":"activity_conflicts"})).await
}

#[tauri::command]
async fn activity_export(query: Value, window: WebviewWindow, backend: State<'_, Backend>) -> CommandResult {
    let Some(path) = rfd::AsyncFileDialog::new()
        .set_parent(&window)
        .set_title("导出文件活动")
        .set_file_name("synccat-activity.csv")
        .add_filter("CSV", &["csv"])
        .save_file()
        .await
    else {
        return Ok(Value::Null);
    };
    if !window.is_visible().unwrap_or(false) {
        return Ok(Value::Null);
    }
    let at = std::time::SystemTime::now().duration_since(std::time::UNIX_EPOCH)
        .map_err(|_| "系统时间不可用。")?;
    let tag = format!("activity-{}", at.as_nanos());
    let count = backend.request(json!({
        "action":"activity_export", "activity":query, "path":path.path(), "file":{"tag":tag}
    })).await?;
    if wait_for_export(&window, &backend, &tag).await? {
        Ok(count)
    } else {
        Ok(Value::Null)
    }
}

#[tauri::command]
async fn authorize_tailnet(backend: State<'_, Backend>) -> Result<bool, String> {
    let current = backend
        .request(json!({"action":"tailnet_authorization_url"}))
        .await?;
    let link = current.as_str().ok_or("Tailnet 授权响应格式有误。")?;
    if link.is_empty() {
        return Ok(false);
    }
    let target = tauri::Url::parse(link).map_err(|_| "Tailnet 授权地址无效。")?;
    if target.scheme() != "https"
        || target.host_str() != Some("login.tailscale.com")
        || !target.username().is_empty()
        || target.password().is_some()
        || target.port().is_some()
        || !target.path().starts_with("/a/")
    {
        return Err("授权链接与官方 Tailscale 地址不匹配。".into());
    }
    let target = target.to_string();
    tauri::async_runtime::spawn_blocking(move || open::that_detached(target))
        .await
        .map_err(|_| "无法打开默认浏览器。")?
        .map_err(|_| "无法打开默认浏览器。")?;
    Ok(true)
}

async fn choose_space_folder(window: &WebviewWindow, title: &str) -> Result<Option<String>, String> {
    let mut picker = rfd::AsyncFileDialog::new().set_parent(window).set_title(title);
    while let Some(folder) = picker.pick_folder().await {
        let path = folder.path().to_str().ok_or("目录路径无法表示为 UTF-8")?;
        let choice = rfd::AsyncMessageDialog::new()
            .set_parent(window)
            .set_title("确认同步目录")
            .set_description(format!("将在以下目录同步文件：\n\n{path}"))
            .set_buttons(rfd::MessageButtons::YesNoCancelCustom(
                "确认".into(), "重新选择".into(), "取消".into(),
            ))
            .show()
            .await;
        match choice {
            rfd::MessageDialogResult::Yes => return Ok(Some(path.to_owned())),
            rfd::MessageDialogResult::No => (),
            rfd::MessageDialogResult::Custom(label) if label == "确认" => return Ok(Some(path.to_owned())),
            rfd::MessageDialogResult::Custom(label) if label == "重新选择" => (),
            _ => return Ok(None),
        }
        picker = rfd::AsyncFileDialog::new().set_parent(window).set_title(title).set_directory(path);
    }
    Ok(None)
}

#[tauri::command]
async fn add_space(window: WebviewWindow, backend: State<'_, Backend>, label: Option<String>) -> CommandResult {
    let Some(path) = choose_space_folder(&window, "选择同步空间的本机目录").await? else { return Ok(Value::Null); };
    backend
        .request(json!({"action":"add_space","path":path,"label":label}))
        .await
}

#[derive(Deserialize, Serialize)]
#[serde(
    tag = "action",
    rename_all = "snake_case",
    rename_all_fields = "camelCase"
)]
enum PeerRequest {
    AddDevice { device_id: String, label: String },
    ConfirmDevice { device_id: String, label: String },
    RenameDevice { device_id: String, label: String },
    OpenPairing,
    ClosePairing,
    RemoveDevice { device_id: String },
    SetDevicePaused { device_id: String, paused: bool },
    ShareSpace { id: String, device_id: String },
    StopSharing { id: String, device_id: String },
    RejectSpace { id: String, device_id: String },
    InspectExit { device_id: String },
    DeviceNetwork { device_id: String },
    DeviceProbe { device_id: String },
    DeviceConnect { device_id: String, route: String, node: String },
    TailnetBind { device_id: String, node: String },
    TailnetUnbind { device_id: String },
    DeviceRoute { device_id: String, route: String },
}

#[tauri::command]
async fn peer_action(request: PeerRequest, backend: State<'_, Backend>) -> CommandResult {
    backend.request(json!(request)).await
}

#[derive(Deserialize, Serialize)]
#[serde(tag = "action", rename_all = "snake_case", rename_all_fields = "camelCase")]
enum LinkInviteRequest {
    Create { folder_id: String, mode: String, channel: String, password: String },
    Revoke { folder_id: String },
    Inspect { link: String, password: String },
    Join { link: String, password: String, #[serde(skip_serializing)] selection_id: u64 },
    Poll { pending_id: String },
    CancelInspect { pending_id: String },
    PeerStatus,
    PeerInvite { node: String, folder_id: String, mode: String },
    PeerProbe { device_id: String, path: String, direction: String, #[serde(rename = "maxMiB")] max_mib: u8, seconds: u8, consent: bool },
    PeerAllow { session_id: String, direction: String, #[serde(rename = "maxMiB")] max_mib: u8, seconds: u8, consent: bool },
    PeerJoin { session_id: String, pair: bool, share: bool },
    PeerCancel { session_id: String },
    PeerDismiss { session_id: String },
}

#[test]
fn session_commands_keep_consent_and_only_the_native_picker_can_supply_a_directory() {
    for input in [
        json!({"action":"peer_status"}),
        json!({"action":"peer_invite","node":"target","folderId":"work","mode":"receiveonly"}),
        json!({"action":"peer_probe","deviceId":"peer","path":"tailnet","direction":"both","maxMiB":64,"seconds":10,"consent":true}),
        json!({"action":"peer_allow","sessionId":"sid","direction":"upload","maxMiB":8,"seconds":2,"consent":true}),
        json!({"action":"peer_join","sessionId":"sid","pair":true,"share":true}),
        json!({"action":"peer_cancel","sessionId":"sid"}),
        json!({"action":"peer_dismiss","sessionId":"sid"}),
    ] {
        let mut posted = input.clone();
        posted["directory"] = json!("/untrusted");
        let request: LinkInviteRequest = serde_json::from_value(posted).unwrap();
        assert_eq!(json!(request), input);
    }
    assert!(serde_json::from_value::<LinkInviteRequest>(json!({"action":"peer_join","sessionId":"sid","pair":true})).is_err());
}

#[test]
fn link_invite_forwards_the_code_and_never_a_webview_path() {
    for input in [
        json!({"action":"create","folderId":"work","mode":"sendreceive","channel":"lan","password":"0007"}),
        json!({"action":"inspect","link":"example","password":"0007"}),
        json!({"action":"join","link":"example","password":"0007"}),
        json!({"action":"poll","pendingId":"handle"}),
        json!({"action":"cancel_inspect","pendingId":"handle"}),
    ] {
        let mut posted = input.clone();
        posted["selectionId"] = json!(42);
        posted["directory"] = json!("/untrusted");
        posted["path"] = json!("/untrusted");
        let request: LinkInviteRequest = serde_json::from_value(posted).unwrap();
        assert_eq!(json!(request), input);
    }
    assert!(serde_json::from_value::<LinkInviteRequest>(json!({"action":"inspect","link":"example"})).is_err());
    assert!(serde_json::from_value::<LinkInviteRequest>(json!({"action":"join","link":"example","password":"0007","path":"/untrusted"})).is_err());
}

#[tauri::command]
async fn link_invite(
    request: LinkInviteRequest,
    window: WebviewWindow,
    backend: State<'_, Backend>,
    folders: State<'_, invite_folder::InviteFolders>,
) -> CommandResult {
    let mut payload = json!({"action":"link_invite","invite":request});
    if let LinkInviteRequest::Join { link, selection_id, .. } = &request {
        invite_folder::check_window(&window)?;
        payload["path"] = json!(folders.path(link, *selection_id)?);
    } else if matches!(request, LinkInviteRequest::PeerJoin { .. }) {
        let Some(path) = choose_space_folder(&window, "选择空文件夹或新建文件夹以加入同步空间").await? else { return Ok(Value::Null); };
        payload["path"] = json!(path);
    }
    backend.request(payload).await
}

#[derive(Default)]
struct InviteLink(Mutex<Option<String>>);

fn open_invite_links(app: &AppHandle, urls: Vec<tauri::Url>) {
    let Some(link) = urls.into_iter().find(|url| {
        let code = url.path().strip_prefix('/').unwrap_or_default();
        url.scheme() == "synccat"
            && url.host_str() == Some("join")
            && url.username().is_empty()
            && url.password().is_none()
            && url.port().is_none()
            && url.query().is_none()
            && url.fragment().is_none()
            && !code.is_empty()
            && code.len() <= 8192
            && code.bytes().all(|ch| ch.is_ascii_alphanumeric() || ch == b'-' || ch == b'_')
    }) else { return };
    if let Ok(mut pending) = app.state::<InviteLink>().0.lock() {
        *pending = Some(link.to_string());
    }
    let _ = app.emit_to("main", "invite-open", ());
}

#[tauri::command]
fn take_invite_link(state: State<'_, InviteLink>) -> Option<String> {
    state.0.lock().ok().and_then(|mut link| link.take())
}

#[tauri::command]
async fn accept_space(
    id: String,
    device_id: String,
    mode: Option<String>,
    window: WebviewWindow,
    backend: State<'_, Backend>,
) -> CommandResult {
    let Some(path) = choose_space_folder(&window, "选择空文件夹或新建文件夹以接收共享空间").await? else { return Ok(Value::Null); };
    backend
        .request(
            json!({"action":"accept_space","id":id,"deviceId":device_id,"path":path,"mode":mode}),
        )
        .await
}

#[tauri::command]
async fn set_space_mode(id: String, mode: String, backend: State<'_, Backend>) -> CommandResult {
    backend
        .request(json!({"action":"set_space_mode","id":id,"mode":mode}))
        .await
}

#[tauri::command]
async fn set_scan_options(
    id: String,
    fs_watcher_enabled: bool,
    rescan_interval_s: i32,
    backend: State<'_, Backend>,
) -> CommandResult {
    backend.request(json!({
        "action": "set_scan_options", "id": id,
        "fsWatcherEnabled": fs_watcher_enabled, "rescanIntervalS": rescan_interval_s,
    })).await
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
async fn native_query(query: Value, backend: State<'_, Backend>) -> CommandResult {
    backend.request(json!({"action":"native","native":query})).await
}

#[tauri::command]
async fn resource_settings(id: Option<String>, resources: Option<Value>, backend: State<'_, Backend>) -> CommandResult {
    let action = if id.is_some() { "space_resources" } else { "node_resources" };
    backend.request(json!({"action":action,"id":id.unwrap_or_default(),"resources":resources})).await
}

#[tauri::command]
async fn scan(id: String, sub: Option<String>, backend: State<'_, Backend>) -> CommandResult {
    let action = if sub.is_some() { "scan_path" } else { "scan" };
    backend.request(json!({"action":action,"id":id,"sub":sub})).await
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
fn create_main_window(app: &AppHandle) -> tauri::Result<()> {
    let page = std::sync::Arc::new(std::sync::atomic::AtomicU64::new(0));
    let loading = page.clone();
    let window = WebviewWindowBuilder::from_config(app, &app.config().app.windows[0])?
        .on_page_load(move |window, payload| {
            if matches!(payload.event(), tauri::webview::PageLoadEvent::Started) {
                window.state::<invite_folder::InviteFolders>().reset();
                notes::loaded(window.app_handle(), &loading);
            }
        })
        .build()?;
    // CloseRequested may still be cancelled by the unsaved-draft guard.
    // Only actual destruction revokes a main window's note sessions.
    let closing = page.clone();
    let handle = app.clone();
    window.on_window_event(move |event| {
        if matches!(event, tauri::WindowEvent::Destroyed) {
            handle.state::<invite_folder::InviteFolders>().reset();
            notes::destroyed(&handle, &closing);
        }
    });
    #[cfg(windows)]
    notes::watch_renderer(&window, page)?;
    #[cfg(windows)]
    if let Ok(hwnd) = window.hwnd() {
        taskbar::install(hwnd.0);
    }
    #[cfg(not(windows))]
    let _ = window;
    Ok(())
}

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
            create_main_window(&app)
        })();
        if let Err(err) = result {
            eprintln!("无法打开主窗口：{err}");
        }
    });
}

fn main() {
    let builder =
        tauri::Builder::default().plugin(tauri_plugin_single_instance::init(|app, args, _| {
            if !args.iter().any(|arg| arg == START_IN_TRAY) {
                reopen_window(app);
            }
        }));
    #[cfg(windows)]
    let builder = builder.plugin(
        tauri_plugin_autostart::Builder::new()
            .args([START_IN_TRAY])
            .build(),
    );
    builder
        .plugin(tauri_plugin_deep_link::init())
        .manage(Mutex::new(()))
        .manage(notes::Notes::default())
        .manage(invite_folder::InviteFolders::default())
        .manage(InviteLink::default())
        .manage(tray::Tray::default())
        .invoke_handler(tauri::generate_handler![
            snapshot,
            set_transfer_paused,
            transfer_limits,
            tailnet_status,
            tailnet_change,
            tailnet_logout,
            replica_key,
            sharing,
            private_note,
            cloud,
            local_recovery,
            local_file,
            space_ignores,
            space_version_settings,
            native_query,
            resource_settings,
            open_location,
            export_local_file,
            activity_query,
            activity_queue,
            activity_conflicts,
            activity_export,
            authorize_tailnet,
            add_space,
            peer_action,
            link_invite,
            invite_folder::pick_invite_folder,
            invite_folder::release_invite_folder,
            take_invite_link,
            observation::observation_query,
            observation::observation_change,
            observation::observation_export,
            accept_space,
            set_space_mode,
            rename_space,
            set_scan_options,
            remove_space,
            set_paused,
            scan,
            open_space,
            restart_engine,
            tray::tray_state,
            tray::tray_action,
            tray::take_tray_destination,
            tray::indicator::tray_status_enabled,
            tray::indicator::set_tray_status_enabled,
            autostart_status,
            set_autostart,
            uninstall_directories,
            open_uninstaller,
            update::update_status,
            update::update_start,
            update::update_import,
            update::update_credential_status,
            update::update_credential_save,
            update::update_credential_clear
        ])
        .setup(|app| {
            let exe = std::env::current_exe()?;
            let bin_dir = exe.parent().ok_or("无法定位桌面程序目录")?.to_owned();
            let data_dir = match std::env::var_os("SYNCCAT_DATA_DIR") {
                Some(path) => PathBuf::from(path),
                None => app.path().app_data_dir()?,
            };
            app.manage(update::Updater::new(&bin_dir, &data_dir));
            app.manage(ExportPicker::default());
            app.manage(tray::indicator::Preference::load(&data_dir));
            app.manage(Backend::new(bin_dir, data_dir));
            if let Some(urls) = app.deep_link().get_current()? {
                open_invite_links(app.handle(), urls);
            }
            let link_window = app.handle().clone();
            app.deep_link().on_open_url(move |event| {
                open_invite_links(&link_window, event.urls());
                reopen_window(&link_window);
            });
            tray::install(app.handle())?;
            if !std::env::args_os().any(|arg| arg == START_IN_TRAY) {
                create_main_window(app.handle())?;
            }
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
                    tauri::async_runtime::block_on(async {
                        app.state::<notes::Notes>().exit(&backend).await;
                        backend.shutdown().await;
                    });
                }
            }
            #[cfg(target_os = "macos")]
            RunEvent::Reopen { .. } => reopen_window(app),
            _ => {}
        });
}
#[cfg(windows)]
fn installed_uninstaller() -> Option<PathBuf> {
    if std::env::var_os("SYNCCAT_DATA_DIR").is_some() {
        return None;
    }
    let executable = std::env::current_exe().ok()?;
    let folder = executable.parent()?;
    let target = folder.join("uninstall.exe");
    let marker = std::fs::read_to_string(folder.join(".synccat-installed")).ok()?;
    (marker.trim() == "nsis-manual-cleanup-v1" && target.symlink_metadata().ok()?.file_type().is_file()).then_some(target)
}

#[tauri::command]
fn uninstall_directories(app: AppHandle) -> Result<Option<[PathBuf; 2]>, String> {
    #[cfg(windows)]
    {
        if installed_uninstaller().is_none() {
            return Ok(None);
        }
        let path_error = |_| "无法读取应用数据目录。".to_owned();
        let roaming = app.path().app_data_dir().map_err(path_error)?;
        let local = app.path().app_local_data_dir().map_err(path_error)?;
        return Ok(Some([roaming, local]));
    }
    #[cfg(not(windows))]
    {
        let _ = app;
        Ok(None)
    }
}

#[tauri::command]
fn open_uninstaller(app: AppHandle) -> Result<(), String> {
    #[cfg(windows)]
    {
        let target = installed_uninstaller().ok_or("当前运行环境没有可用的安装程序。")?;
        std::process::Command::new(target).spawn().map_err(|err| format!("无法打开卸载向导：{err}"))?;
        app.exit(0);
        Ok(())
    }
    #[cfg(not(windows))]
    {
        let _ = app;
        Err("当前平台没有 Windows 卸载向导。".into())
    }
}
