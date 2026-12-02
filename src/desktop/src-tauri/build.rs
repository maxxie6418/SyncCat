use std::env;

fn main() {
    println!("cargo:rerun-if-changed=../../VERSION");
    let version = include_str!("../../VERSION").trim();
    let mut config: serde_json::Value = env::var("TAURI_CONFIG")
        .ok()
        .map(|value| serde_json::from_str(&value).expect("invalid TAURI_CONFIG"))
        .unwrap_or_else(|| serde_json::json!({}));
    config["version"] = version.into();
    let config = config.to_string();
    env::set_var("TAURI_CONFIG", &config);
    println!("cargo:rustc-env=TAURI_CONFIG={config}");
    tauri_build::build();
}
