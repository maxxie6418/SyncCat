use crate::{Backend, CommandResult};
use serde::{Deserialize, Serialize};
use serde_json::{json, Value};
use std::{
    fs::{self, File, OpenOptions},
    io::{BufWriter, Write},
    time::{SystemTime, UNIX_EPOCH},
};
use tauri::{State, WebviewWindow};

#[derive(Clone, Deserialize, Serialize)]
#[serde(rename_all = "camelCase")]
pub struct Query {
    mode: String,
    device_id: Option<String>,
    from: i64,
    to: i64,
    cursor: Option<Value>,
}

#[tauri::command]
pub async fn observation_query(query: Query, backend: State<'_, Backend>) -> CommandResult {
    backend
        .request(json!({"action": "observation_query", "query": query}))
        .await
}

#[tauri::command]
pub async fn observation_change(
    device_id: Option<String>,
    backend: State<'_, Backend>,
) -> CommandResult {
    let request = match device_id {
        Some(device) => json!({"action": "observation_start", "deviceId": device}),
        None => json!({"action": "observation_stop"}),
    };
    backend.request(request).await
}

async fn write_records(
    file: File,
    backend: &Backend,
    mut query: Query,
    at: u128,
) -> Result<usize, String> {
    let versions = backend
        .request(json!({"action": "observation_versions"}))
        .await?;
    let mut output = BufWriter::new(file);
    let mut count = 0;
    let mut gap = false;
    writeln!(
        output,
        "{}",
        json!({"kind": "metadata", "formatVersion": 1,
        "at": at, "from": query.from, "to": query.to, "versions": versions})
    )
    .map_err(|_| "无法写入导出文件。")?;
    query.cursor = None;
    loop {
        let page = backend
            .request(json!({"action": "observation_query", "query": query}))
            .await?;
        let records = page["records"].as_array().ok_or("网络记录响应不完整。")?;
        for record in records {
            writeln!(output, "{record}").map_err(|_| "无法写入导出文件。")?;
        }
        count += records.len();
        gap |= page["gap"].as_bool().unwrap_or(false)
            || page["writeGap"].as_bool().unwrap_or(false);
        let Some(next) = page.get("next").filter(|value| !value.is_null()) else {
            break;
        };
        if query.cursor.as_ref() == Some(next) {
            return Err("网络记录分页未前进，请重新导出。".into());
        }
        query.cursor = Some(next.clone());
    }
    if gap {
        writeln!(
            output,
            "{}",
            json!({"kind": "export_warning", "reason": "history_gap"})
        )
        .map_err(|_| "无法写入导出文件。")?;
    }
    output.flush().map_err(|_| "无法保存导出文件。")?;
    Ok(count)
}

#[tauri::command]
pub async fn observation_export(
    query: Query,
    window: WebviewWindow,
    backend: State<'_, Backend>,
) -> Result<Option<usize>, String> {
    let Some(path) = rfd::AsyncFileDialog::new()
        .set_parent(&window)
        .set_title("导出脱敏网络诊断")
        .set_file_name("SyncCat-network-diagnostics.jsonl")
        .add_filter("JSON Lines", &["jsonl"])
        .save_file()
        .await
    else {
        return Ok(None);
    };
    let path = path.path();
    let at = SystemTime::now()
        .duration_since(UNIX_EPOCH)
        .map_err(|_| "系统时间不可用。")?;
    let temp = path.with_extension(format!("{}.{}.part", std::process::id(), at.as_nanos()));
    let file = OpenOptions::new()
        .write(true)
        .create_new(true)
        .open(&temp)
        .map_err(|_| "无法创建导出文件。")?;
    let result = write_records(file, &backend, query, at.as_millis())
        .await
        .and_then(|count| {
            fs::rename(&temp, path)
                .map(|_| Some(count))
                .map_err(|_| "无法保存导出文件。".into())
        });
    if result.is_err() {
        let _ = fs::remove_file(temp);
    }
    result
}
