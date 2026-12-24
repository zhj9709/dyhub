// 事件总线 + 去重器
//
// 总线为每个订阅者维护独立的无界队列：发布时同步扇出、永不静默丢事件
// （对齐 Node 版 EventBus 的同步逐个回调语义；慢消费端只在自身队列里积压）。

package backend

import (
	"sync"
	"sync/atomic"
)

type EventBus struct {
	nextID         atomic.Uint64
	mu             sync.RWMutex
	subscribers    map[uint64]*EventSubscription
	totalPublished atomic.Uint64
}

func NewEventBus() *EventBus {
	return &EventBus{subscribers: make(map[uint64]*EventSubscription)}
}

func (b *EventBus) Publish(ev *DanmakuEvent) {
	b.totalPublished.Add(1)
	b.mu.RLock()
	subs := make([]*EventSubscription, 0, len(b.subscribers))
	for _, s := range b.subscribers {
		subs = append(subs, s)
	}
	b.mu.RUnlock()
	var stale []uint64
	for _, s := range subs {
		if !s.push(ev) {
			stale = append(stale, s.id)
		}
	}
	if len(stale) > 0 {
		b.mu.Lock()
		for _, id := range stale {
			if old, ok := b.subscribers[id]; ok && old.closed() {
				delete(b.subscribers, id)
			}
		}
		b.mu.Unlock()
	}
}

func (b *EventBus) Subscribe() *EventSubscription {
	id := b.nextID.Add(1)
	sub := newEventSubscription(id)
	b.mu.Lock()
	b.subscribers[id] = sub
	b.mu.Unlock()
	return sub
}

// unsubscribe 显式退订。
func (b *EventBus) unsubscribe(sub *EventSubscription) {
	sub.Close()
	b.mu.Lock()
	delete(b.subscribers, sub.id)
	b.mu.Unlock()
}

func (b *EventBus) SubscriberCount() int {
	b.mu.RLock()
	defer b.mu.RUnlock()
	return len(b.subscribers)
}

func (b *EventBus) TotalPublished() uint64 {
	return b.totalPublished.Load()
}

type EventSubscription struct {
	id        uint64
	mu        sync.Mutex
	queue     []*DanmakuEvent
	notify    chan struct{}
	out       chan *DanmakuEvent
	done      chan struct{}
	closedFlg atomic.Bool
	once      sync.Once
}

func newEventSubscription(id uint64) *EventSubscription {
	s := &EventSubscription{
		id:     id,
		notify: make(chan struct{}, 1),
		out:    make(chan *DanmakuEvent),
		done:   make(chan struct{}),
	}
	go s.pump()
	return s
}

func (s *EventSubscription) pump() {
	defer close(s.out)
	for {
		s.mu.Lock()
		if len(s.queue) > 0 {
			ev := s.queue[0]
			s.queue = s.queue[1:]
			if len(s.queue) == 0 {
				s.queue = nil
			}
			s.mu.Unlock()
			select {
			case s.out <- ev:
			case <-s.done:
				return
			}
			continue
		}
		s.mu.Unlock()
		select {
		case <-s.notify:
		case <-s.done:
			return
		}
	}
}

func (s *EventSubscription) push(ev *DanmakuEvent) bool {
	if s.closed() {
		return false
	}
	s.mu.Lock()
	if s.closedFlg.Load() {
		s.mu.Unlock()
		return false
	}
	s.queue = append(s.queue, ev)
	s.mu.Unlock()
	select {
	case s.notify <- struct{}{}:
	default:
	}
	return true
}

func (s *EventSubscription) closed() bool {
	return s.closedFlg.Load()
}

// C 返回事件通道；消费端退出时调用 Close 释放订阅。
func (s *EventSubscription) C() <-chan *DanmakuEvent {
	return s.out
}

// Recv 接收下一条事件；无事件时阻塞，Close 后 ok=false。
func (s *EventSubscription) Recv() (*DanmakuEvent, bool) {
	ev, ok := <-s.out
	return ev, ok
}

func (s *EventSubscription) Close() {
	s.once.Do(func() {
		s.closedFlg.Store(true)
		close(s.done)
	})
}

type Deduplicator struct {
	seen     map[string]struct{}
	queue    []string
	head     int
	capacity int
}

func NewDeduplicator(capacity int) *Deduplicator {
	return &Deduplicator{seen: make(map[string]struct{}), capacity: capacity}
}

// IsDuplicate 返回 true 表示重复（应丢弃）。
func (d *Deduplicator) IsDuplicate(id string) bool {
	if _, ok := d.seen[id]; ok {
		return true
	}
	d.seen[id] = struct{}{}
	d.queue = append(d.queue, id)
	if len(d.queue)-d.head > d.capacity {
		old := d.queue[d.head]
		d.head++
		delete(d.seen, old)
		if d.head > 4096 && d.head*2 > len(d.queue) {
			d.queue = append([]string(nil), d.queue[d.head:]...)
			d.head = 0
		}
	}
	return false
}
