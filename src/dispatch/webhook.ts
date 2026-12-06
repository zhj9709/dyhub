/**
 * Webhook 事件投递 —— 面向服务端消费端（BFF / 机器人 / 外部系统）
 *
 * 为每个直播间配置 webhook URL，事件按房间异步 POST 到目标地址。
 * 支持签名（HMAC-SHA256，secret 配置）以校验来源。
 */

import { createHmac } from 'node:crypto';
import { EventBus } from '../pipeline/eventBus.js';
import { eventMatches, type DanmakuEvent, type EventFilter } from '../types/events.js';

export interface WebhookTarget {
  id: string;
  roomId: string;          // 订阅哪个房间（* 表示全部）
  url: string;
  secret?: string;
  types?: string[];        // 订阅哪些事件类型
  /** 财富 / 荣誉等级下限（选填，与 WS/SSE 的 minPayLevel 同义） */
  minPayLevel?: number;
  /** 粉丝团等级下限（选填） */
  minFansLevel?: number;
  /** 礼物钻石数下限（选填，仅作用于 gift 事件） */
  minGiftDiamond?: number;
  /** 是否把等级隐藏（payLevel = 0）的用户一并过滤掉（选填，默认放行） */
  excludeHiddenLevel?: boolean;
}

export class WebhookDispatcher {
  private bus: EventBus;
  private targets: WebhookTarget[] = [];
  private busSub: number;
  private delivered = 0;

  constructor(bus: EventBus) {
    this.bus = bus;
    this.busSub = bus.subscribe(undefined, (ev) => this.deliver(ev));
  }

  addTarget(target: WebhookTarget): void {
    this.targets.push(target);
  }

  removeTarget(id: string): void {
    this.targets = this.targets.filter((t) => t.id !== id);
  }

  listTargets(): WebhookTarget[] {
    return this.targets;
  }

  private deliver(ev: DanmakuEvent): void {
    for (const t of this.targets) {
      // 与 WS / SSE 共用同一套过滤语义（房间 / 类型 / 等级下限）
      const filter: EventFilter = {
        roomId: t.roomId === '*' ? undefined : t.roomId,
        type: t.types && t.types.length ? (t.types as EventFilter['type']) : undefined,
        minPayLevel: t.minPayLevel,
        minFansLevel: t.minFansLevel,
        minGiftDiamond: t.minGiftDiamond,
        excludeHiddenLevel: t.excludeHiddenLevel,
      };
      if (!eventMatches(ev, filter)) continue;
      this.post(t, ev);
    }
  }

  private post(t: WebhookTarget, ev: DanmakuEvent): void {
    const body = JSON.stringify(ev);
    const headers: Record<string, string> = { 'Content-Type': 'application/json' };
    if (t.secret) {
      const sig = createHmac('sha256', t.secret).update(body).digest('hex');
      headers['X-DyHub-Signature'] = `sha256=${sig}`;
    }
    fetch(t.url, {
      method: 'POST',
      headers,
      body,
      signal: AbortSignal.timeout(5000),
    })
      .then((r) => {
        if (r.ok) this.delivered++;
      })
      .catch(() => {
        /* 投递失败静默，可扩展重试/死信 */
      });
  }

  stats() {
    return { targets: this.targets.length, delivered: this.delivered };
  }

  close(): void {
    this.bus.unsubscribe(this.busSub);
  }
}
