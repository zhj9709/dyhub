pub mod browser;
pub mod bus;
pub mod cdp;
pub mod collector;
pub mod lightweight;
pub mod login;
pub mod normalizer;
pub mod proto;
pub mod room_meta;
pub mod runtime;
pub mod server;
pub mod sign;
pub mod store;
pub mod types;

/// 桌面端是 GUI 子系统（无控制台），日志写入 `data/desktop.log`，同时尽量写到 stderr（终端启动时可见）。
pub fn log(msg: impl AsRef<str>) {
    use std::io::Write;
    let line = format!(
        "[{}] {}",
        chrono::Local::now().format("%Y-%m-%d %H:%M:%S"),
        msg.as_ref()
    );
    let _ = writeln!(std::io::stderr(), "{}", line);
    let path = store::data_dir().join("desktop.log");
    if let Some(parent) = path.parent() {
        let _ = std::fs::create_dir_all(parent);
    }
    if let Ok(mut f) = std::fs::OpenOptions::new()
        .create(true)
        .append(true)
        .open(&path)
    {
        let _ = writeln!(f, "{}", line);
    }
}
