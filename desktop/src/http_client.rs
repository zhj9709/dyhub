//! GPUI 用的 HTTP 客户端实现（基于 reqwest），用于加载远程头像 / 图片资源。
//!
//! GPUI 的图片加载回调运行在 GPUI 自己的执行器线程上，而 reqwest 需要 Tokio 运行时，
//! 因此这里持有一个独立的小型 Tokio 运行时，把请求派发到该运行时上执行。

use std::io::Read as _;
use std::sync::Arc;
use std::time::Duration;

use anyhow::Result;
use futures_util::future::BoxFuture;
use futures_util::AsyncReadExt as _;
use gpui_kit::http_client::{AsyncBody, HttpClient, Inner, Request, Response, Url};

const USER_AGENT: &str = "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/131.0.0.0 Safari/537.36";

pub struct ReqwestHttpClient {
    client: reqwest::Client,
    rt: Arc<tokio::runtime::Runtime>,
    user_agent: http::HeaderValue,
}

impl ReqwestHttpClient {
    pub fn new() -> Arc<Self> {
        let rt = tokio::runtime::Builder::new_multi_thread()
            .worker_threads(1)
            .enable_all()
            .thread_name("dyhub-http")
            .build()
            .expect("failed to start http runtime");
        let client = {
            let _guard = rt.enter();
            reqwest::Client::builder()
                .user_agent(USER_AGENT)
                .connect_timeout(Duration::from_secs(8))
                .timeout(Duration::from_secs(20))
                .build()
                .unwrap_or_else(|_| reqwest::Client::new())
        };
        Arc::new(Self {
            client,
            rt: Arc::new(rt),
            user_agent: http::HeaderValue::from_static(USER_AGENT),
        })
    }
}

impl HttpClient for ReqwestHttpClient {
    fn user_agent(&self) -> Option<&http::HeaderValue> {
        Some(&self.user_agent)
    }

    fn proxy(&self) -> Option<&Url> {
        None
    }

    fn send(&self, req: Request<AsyncBody>) -> BoxFuture<'static, Result<Response<AsyncBody>>> {
        let client = self.client.clone();
        let rt = self.rt.clone();
        Box::pin(async move {
            let (parts, body) = req.into_parts();
            let bytes = read_body(body).await?;
            let handle = rt.spawn(async move {
                let method = reqwest::Method::from_bytes(parts.method.as_str().as_bytes())?;
                let url = reqwest::Url::parse(&parts.uri.to_string())?;
                let mut builder = client.request(method, url);
                for (name, value) in parts.headers.iter() {
                    builder = builder.header(name.as_str(), value.as_bytes());
                }
                let resp = builder.body(bytes).send().await?;
                let status = http::StatusCode::from_u16(resp.status().as_u16())?;
                let mut headers = http::HeaderMap::new();
                for (name, value) in resp.headers() {
                    if let (Ok(n), Ok(v)) = (
                        http::HeaderName::from_bytes(name.as_str().as_bytes()),
                        http::HeaderValue::from_bytes(value.as_bytes()),
                    ) {
                        headers.append(n, v);
                    }
                }
                let bytes = resp.bytes().await?;
                let mut out = Response::builder()
                    .status(status)
                    .body(AsyncBody::from_bytes(bytes))?;
                *out.headers_mut() = headers;
                Ok::<_, anyhow::Error>(out)
            });
            match handle.await {
                Ok(res) => res,
                Err(e) => Err(anyhow::anyhow!("http task failed: {}", e)),
            }
        })
    }
}

async fn read_body(body: AsyncBody) -> Result<Vec<u8>> {
    match body.0 {
        Inner::Empty => Ok(Vec::new()),
        Inner::Bytes(mut cursor) => {
            let mut buf = Vec::new();
            cursor.read_to_end(&mut buf)?;
            Ok(buf)
        }
        Inner::AsyncReader(mut reader) => {
            let mut buf = Vec::new();
            reader.read_to_end(&mut buf).await?;
            Ok(buf)
        }
    }
}
