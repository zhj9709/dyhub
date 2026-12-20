#![cfg_attr(windows, windows_subsystem = "windows")]

extern crate gpui_kit as gpui;

mod backend;
mod http_client;
mod ui;

fn main() {
    if let Err(e) = ui::run() {
        backend::log(format!("DyHub 桌面客户端启动失败: {:#}", e));
        std::process::exit(1);
    }
}
