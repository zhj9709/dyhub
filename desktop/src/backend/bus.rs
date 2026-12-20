//! 事件总线 + 去重器
//!
//! 总线为每个订阅者维护独立的无界队列：发布时同步扇出、永不静默丢事件
//! （对齐 Node 版 EventBus 的同步逐个回调语义；慢消费端只在自身队列里积压）。

use std::collections::{HashMap, HashSet, VecDeque};
use std::sync::atomic::{AtomicU64, Ordering};
use std::sync::{Arc, Mutex};

use super::types::DanmakuEvent;

struct BusInner {
    next_id: AtomicU64,
    subscribers: Mutex<HashMap<u64, async_channel::Sender<DanmakuEvent>>>,
    total_published: AtomicU64,
}

#[derive(Clone)]
pub struct EventBus {
    inner: Arc<BusInner>,
}

/// 订阅句柄：离开作用域（drop）时自动从总线退订。
pub struct EventSubscription {
    id: u64,
    bus: EventBus,
    rx: async_channel::Receiver<DanmakuEvent>,
}

impl EventSubscription {
    pub async fn recv(&self) -> Result<DanmakuEvent, async_channel::RecvError> {
        self.rx.recv().await
    }
}

impl Drop for EventSubscription {
    fn drop(&mut self) {
        if let Ok(mut subs) = self.bus.inner.subscribers.lock() {
            subs.remove(&self.id);
        }
    }
}

impl EventBus {
    pub fn new() -> Self {
        Self {
            inner: Arc::new(BusInner {
                next_id: AtomicU64::new(1),
                subscribers: Mutex::new(HashMap::new()),
                total_published: AtomicU64::new(0),
            }),
        }
    }

    pub fn publish(&self, ev: DanmakuEvent) {
        self.inner.total_published.fetch_add(1, Ordering::SeqCst);
        let targets: Vec<(u64, async_channel::Sender<DanmakuEvent>)> = {
            let subs = self.inner.subscribers.lock().unwrap();
            subs.iter().map(|(id, tx)| (*id, tx.clone())).collect()
        };
        if targets.is_empty() {
            return;
        }
        let mut stale: Vec<u64> = Vec::new();
        for (id, tx) in targets {
            if tx.try_send(ev.clone()).is_err() {
                stale.push(id);
            }
        }
        if !stale.is_empty() {
            let mut subs = self.inner.subscribers.lock().unwrap();
            for id in stale {
                subs.remove(&id);
            }
        }
    }

    pub fn subscribe(&self) -> EventSubscription {
        let (tx, rx) = async_channel::unbounded();
        let id = self.inner.next_id.fetch_add(1, Ordering::SeqCst);
        self.inner.subscribers.lock().unwrap().insert(id, tx);
        EventSubscription {
            id,
            bus: self.clone(),
            rx,
        }
    }

    pub fn subscriber_count(&self) -> usize {
        self.inner.subscribers.lock().unwrap().len()
    }

    pub fn total_published(&self) -> u64 {
        self.inner.total_published.load(Ordering::SeqCst)
    }
}

pub struct Deduplicator {
    seen: HashSet<String>,
    queue: VecDeque<String>,
    capacity: usize,
}

impl Deduplicator {
    pub fn new(capacity: usize) -> Self {
        Self {
            seen: HashSet::new(),
            queue: VecDeque::new(),
            capacity,
        }
    }

    /// 返回 true 表示重复（应丢弃）
    pub fn is_duplicate(&mut self, id: &str) -> bool {
        if self.seen.contains(id) {
            return true;
        }
        self.seen.insert(id.to_string());
        self.queue.push_back(id.to_string());
        while self.queue.len() > self.capacity {
            if let Some(old) = self.queue.pop_front() {
                self.seen.remove(&old);
            }
        }
        false
    }
}

pub type SharedDeduplicator = Arc<Mutex<Deduplicator>>;
