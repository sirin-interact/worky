fn main() {
    // Rust-only lint/check jobs do not run the Tauri frontend build hooks.
    // Tauri dev/build populates this directory before bundling the app.
    std::fs::create_dir_all("../../mobile/dist/desktop").expect("mobile resource directory");
    tauri_build::build()
}
