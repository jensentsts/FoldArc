#![cfg_attr(windows, windows_subsystem = "windows")]
fn main() -> std::io::Result<()> {
    let app = std::env::current_exe()?.with_file_name("FoldArc.exe");
    std::process::Command::new(app).spawn()?;
    Ok(())
}
