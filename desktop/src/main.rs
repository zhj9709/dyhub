#![cfg_attr(all(windows, not(debug_assertions)), windows_subsystem = "windows")]

extern crate gpui_kit as gpui;

mod backend;
mod ui;

fn main() {
    if let Err(e) = ui::run() {
        eprintln!("DyHub 桌面客户端启动失败: {:#}", e);
        std::process::exit(1);
    }
}
