//! 轻量内核签名支持 —— 通过 QuickJS (rquickjs) 加载 third_party/douyin-sign 脚本
//!
//! a_bogus.js / sign.js 为 AGPL-3.0 第三方资产，通过 JS 沙箱加载执行，不修改、不并入 MIT 代码。
//! 签名引擎运行在独立线程里（QuickJS 上下文非线程安全），调用方用异步 oneshot 获取结果。

use std::path::PathBuf;
use std::sync::mpsc::{self, Sender};
use std::sync::OnceLock;
use std::thread;

use anyhow::{anyhow, Context as _, Result};

const UA: &str =
    "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/140.0.0.0 Safari/537.36 Edg/140.0.0.0";

enum SignRequest {
    Ab {
        param_str: String,
        ua: String,
        reply: tokio::sync::oneshot::Sender<Result<String>>,
    },
    Sign {
        md5: String,
        reply: tokio::sync::oneshot::Sender<Result<String>>,
    },
}

struct SignWorker {
    tx: Sender<SignRequest>,
}

fn find_sign_dir() -> Result<PathBuf> {
    let mut candidates: Vec<PathBuf> = Vec::new();
    if let Ok(dir) = std::env::var("DYHUB_SIGN_DIR") {
        if !dir.trim().is_empty() {
            candidates.push(PathBuf::from(dir));
        }
    }
    if let Ok(cwd) = std::env::current_dir() {
        for dir in cwd.ancestors() {
            candidates.push(dir.join("third_party").join("douyin-sign"));
        }
    }
    if let Ok(exe) = std::env::current_exe() {
        if let Some(exe_dir) = exe.parent() {
            for dir in exe_dir.ancestors() {
                candidates.push(dir.join("third_party").join("douyin-sign"));
            }
        }
    }
    for c in candidates {
        if c.join("a_bogus.js").exists() && c.join("sign.js").exists() {
            return Ok(c);
        }
    }
    Err(anyhow!(
        "未找到 third_party/douyin-sign 签名脚本（可用 DYHUB_SIGN_DIR 指定目录）"
    ))
}

fn worker() -> Result<&'static SignWorker> {
    static WORKER: OnceLock<SignWorker> = OnceLock::new();
    if let Some(w) = WORKER.get() {
        return Ok(w);
    }
    let sign_dir = find_sign_dir()?;
    let ab_source = std::fs::read_to_string(sign_dir.join("a_bogus.js"))
        .context("读取 a_bogus.js 失败")?;
    let sign_source =
        std::fs::read_to_string(sign_dir.join("sign.js")).context("读取 sign.js 失败")?;
    let (tx, rx) = mpsc::channel::<SignRequest>();
    let (init_tx, init_rx) = mpsc::channel::<Result<(), String>>();
    thread::Builder::new()
        .name("dyhub-sign".to_string())
        .spawn(move || {
            let engines = run_worker(ab_source, sign_source, &init_tx);
            if engines.is_none() {
                return;
            }
            let (mut ab_ctx, mut sign_ctx) = engines.unwrap();
            while let Ok(req) = rx.recv() {
                match req {
                    SignRequest::Ab {
                        param_str,
                        ua,
                        reply,
                    } => {
                        let result = ab_ctx.get_ab(&param_str, &ua);
                        let _ = reply.send(result);
                    }
                    SignRequest::Sign { md5, reply } => {
                        let result = sign_ctx.get_sign(&md5);
                        let _ = reply.send(result);
                    }
                }
            }
        })
        .context("启动签名线程失败")?;
    match init_rx.recv() {
        Ok(Ok(())) => {}
        Ok(Err(e)) => return Err(anyhow!("签名脚本初始化失败: {}", e)),
        Err(_) => return Err(anyhow!("签名线程初始化中断")),
    }
    let worker = SignWorker { tx };
    let _ = WORKER.set(worker);
    Ok(WORKER.get().unwrap())
}

struct JsEngine {
    rt: rquickjs::Runtime,
    ctx: rquickjs::Context,
}

struct AbEngine(JsEngine);
struct SignEngine(JsEngine);

impl JsEngine {
    fn new(prefix: &str, source: &str) -> Result<Self, String> {
        let rt = rquickjs::Runtime::new().map_err(|e| format!("Runtime::new: {}", e))?;
        let ctx = rquickjs::Context::full(&rt).map_err(|e| format!("Context::full: {}", e))?;
        ctx.with(|ctx| {
            use rquickjs::CatchResultExt;
            ctx.eval::<(), _>(prefix)
                .catch(&ctx)
                .map_err(|e| format!("prefix eval: {:?}", e))?;
            ctx.eval::<(), _>(source)
                .catch(&ctx)
                .map_err(|e| format!("script eval: {:?}", e))?;
            Ok::<(), String>(())
        })?;
        Ok(Self { rt, ctx })
    }
}

impl AbEngine {
    fn get_ab(&mut self, param_str: &str, ua: &str) -> Result<String> {
        let _ = &self.0.rt;
        self.0.ctx.with(|ctx| {
            let func: rquickjs::Function = ctx
                .globals()
                .get("get_ab")
                .map_err(|e| anyhow!("读取 get_ab 失败: {}", e))?;
            use rquickjs::CatchResultExt;
            let result: String = func
                .call((param_str.to_string(), ua.to_string()))
                .catch(&ctx)
                .map_err(|e| anyhow!("调用 get_ab 失败: {:?}", e))?;
            Ok(result)
        })
    }
}

impl SignEngine {
    fn get_sign(&mut self, md5: &str) -> Result<String> {
        let _ = &self.0.rt;
        self.0.ctx.with(|ctx| {
            let func: rquickjs::Function = ctx
                .globals()
                .get("get_sign")
                .map_err(|e| anyhow!("读取 get_sign 失败: {}", e))?;
            let result: String = func
                .call((md5.to_string(),))
                .map_err(|e| anyhow!("调用 get_sign 失败: {}", e))?;
            Ok(result)
        })
    }
}

fn run_worker(
    ab_source: String,
    sign_source: String,
    init_tx: &Sender<Result<(), String>>,
) -> Option<(AbEngine, SignEngine)> {
    const CONSOLE_SHIM: &str = r#"
var console = {
  log: function () {}, warn: function () {}, error: function () {},
  info: function () {}, debug: function () {}, trace: function () {}
};
var document = {};
var window = {};
var self = {};
var location = { href: 'https://live.douyin.com/', protocol: 'https:', host: 'live.douyin.com' };
var setTimeout = function () { return 0; };
var clearTimeout = function () {};
var setInterval = function () { return 0; };
var clearInterval = function () {};
"#;
    let ab = match JsEngine::new(CONSOLE_SHIM, &ab_source) {
        Ok(v) => AbEngine(v),
        Err(e) => {
            let _ = init_tx.send(Err(format!("a_bogus.js: {}", e)));
            return None;
        }
    };
    let sign_prefix = format!(
        "{} \nvar navigator = {{ userAgent: '{}' }};\n",
        CONSOLE_SHIM, UA
    );
    let sign = match JsEngine::new(&sign_prefix, &sign_source) {
        Ok(v) => SignEngine(v),
        Err(e) => {
            let _ = init_tx.send(Err(format!("sign.js: {}", e)));
            return None;
        }
    };
    let _ = init_tx.send(Ok(()));
    Some((ab, sign))
}

pub async fn get_ab(param_str: String, ua: String) -> Result<String> {
    let tx = worker()?.tx.clone();
    let (reply, rx) = tokio::sync::oneshot::channel();
    tx.send(SignRequest::Ab {
        param_str,
        ua,
        reply,
    })
    .map_err(|_| anyhow!("签名线程已退出"))?;
    rx.await.map_err(|_| anyhow!("签名线程响应中断"))?
}

pub async fn get_sign(md5: String) -> Result<String> {
    let tx = worker()?.tx.clone();
    let (reply, rx) = tokio::sync::oneshot::channel();
    tx.send(SignRequest::Sign { md5, reply })
        .map_err(|_| anyhow!("签名线程已退出"))?;
    rx.await.map_err(|_| anyhow!("签名线程响应中断"))?
}

/// __ac_signature 算法（移植自 DouyinLiveWebFetcher/ac_signature.py）
pub fn ac_signature(site: &str, nonce: &str, ua: &str, ts: u64) -> String {
    let units = |s: &str| -> Vec<u32> { s.encode_utf16().map(|u| u as u32).collect() };
    let cal1 = |s: &str, iv: u32| -> u32 {
        let mut k = iv;
        for c in units(s) {
            k = (k ^ c).wrapping_mul(65599);
        }
        k
    };
    let cal2 = |s: &str, iv: u32| -> u32 {
        let u = units(s);
        let a = u.len() as u32;
        let mut k = iv;
        if a == 0 {
            return k;
        }
        for _ in 0..32 {
            let idx = (k % a) as usize;
            k = k.wrapping_mul(65599).wrapping_add(u[idx]);
        }
        k
    };
    let cal3 = |s: &str, iv: u32| -> u32 {
        let mut k = iv;
        for c in units(s) {
            k = k.wrapping_mul(65599).wrapping_add(c);
        }
        k
    };
    let chr = |c: u32| -> char {
        let v = if c < 26 {
            c + 65
        } else if c < 52 {
            c + 71
        } else if c < 62 {
            c - 4
        } else {
            c - 17
        };
        char::from_u32(v).unwrap_or('?')
    };
    let enc = |n: u32| -> String {
        let mut s = String::new();
        let mut i: i32 = 24;
        while i >= 0 {
            s.push(chr((n >> (i as u32)) & 63));
            i -= 6;
        }
        s
    };
    let s1 = cal1(site, 0);
    let s3 = cal1(site, 0);
    let s5 = cal2(site, 0);
    let s2 = cal2(ua, s1);
    let s4 = cal3(ua, s3);
    let s6 = cal3(ua, s5);
    let s7 = s1.wrapping_add(s2);
    let s8 = s3.wrapping_add(s4);
    let s9 = s5.wrapping_add(s6);
    let s10 = s7.wrapping_add(s8);
    let s11 = s8.wrapping_add(s9);
    let s12 = s10.wrapping_add(s11);
    let s13 = s1
        .wrapping_add(s4)
        .wrapping_add(s5)
        .wrapping_add(s7)
        .wrapping_add(s9)
        .wrapping_add(s11);
    let s14 = s2
        .wrapping_add(s3)
        .wrapping_add(s6)
        .wrapping_add(s8)
        .wrapping_add(s10)
        .wrapping_add(s12);
    let s15 = s13.wrapping_add(s14);
    let t = (ts & 0xffff_ffff) as u32;
    let _ = nonce;
    format!("{}{}{}{}", enc(t), enc(s12), enc(s15), enc(t))
}

#[allow(dead_code)]
pub fn lightweight_ua() -> &'static str {
    UA
}

#[cfg(test)]
mod tests {
    #[test]
    fn ac_signature_regression_shape() {
        let sig = super::ac_signature("www.douyin.com", "nonce", "Mozilla/5.0", 1700000000);
        assert_eq!(sig.len(), 20);
    }
}
