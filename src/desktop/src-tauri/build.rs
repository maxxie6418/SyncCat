use std::{env, fs, path::PathBuf};

fn main() {
    let manifest_dir =
        PathBuf::from(env::var_os("CARGO_MANIFEST_DIR").expect("missing manifest directory"));
    println!("cargo:rerun-if-changed=icons/icon.ico");
    let version_path = manifest_dir.join("../../VERSION");
    println!("cargo:rerun-if-changed={}", version_path.display());
    let version = fs::read_to_string(version_path).expect("could not read the SyncCat version");
    let mut config: serde_json::Value = env::var("TAURI_CONFIG")
        .ok()
        .map(|value| serde_json::from_str(&value).expect("invalid TAURI_CONFIG"))
        .unwrap_or_else(|| serde_json::json!({}));
    config["version"] = version.trim().into();
    let config = config.to_string();
    env::set_var("TAURI_CONFIG", &config);
    println!("cargo:rustc-env=TAURI_CONFIG={config}");
    tauri_build::build();
}
