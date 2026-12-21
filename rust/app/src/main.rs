#![cfg_attr(windows, windows_subsystem = "windows")]

#[cfg(windows)]
mod desktop;

mod releases;

#[cfg(windows)]
fn main() {
    if let Err(error) = desktop::run() {
        desktop::failure(&error.to_string());
        std::process::exit(1);
    }
}

#[cfg(any(unix, test))]
mod portable;

#[cfg(not(windows))]
fn main() {
    #[cfg(unix)]
    if portable::desktop_requested() {
        if let Err(error) = portable::run() {
            eprintln!("{error}");
            std::process::exit(1);
        }
        return;
    }
    foldarc::cli::main();
}
