//! 事件总线 + 去重器（tokio broadcast）

use std::collections::{HashSet, VecDeque};
use std::sync::atomic::{AtomicU64, Ordering};
use std::sync::{Arc, Mutex};

use tokio::sync::broadcast;

use super::types::DanmakuEvent;

#[derive(Clone)]
pub struct EventBus {
    tx: broadcast::Sender<DanmakuEvent>,
    total_published: Arc<AtomicU64>,
}

impl EventBus {
    pub fn new() -> Self {
        let (tx, _) = broadcast::channel(16_384);
        Self {
            tx,
            total_published: Arc::new(AtomicU64::new(0)),
        }
    }

    pub fn publish(&self, ev: DanmakuEvent) {
        self.total_published.fetch_add(1, Ordering::SeqCst);
        let _ = self.tx.send(ev);
    }

    pub fn subscribe(&self) -> broadcast::Receiver<DanmakuEvent> {
        self.tx.subscribe()
    }

    pub fn total_published(&self) -> u64 {
        self.total_published.load(Ordering::SeqCst)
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
