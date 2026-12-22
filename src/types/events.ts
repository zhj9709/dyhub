/**
 * 标准化事件协议 —— 弹幕中台的"普通话"
 *
 * 采集层将各平台私有协议（protobuf / JSON）归一为统一事件模型，
 * 消费端（规则引擎 / AI 助理 / 弹幕游戏 / 监控）只依赖本协议，不感知平台细节。
 *
 * 事件模型核心字段：
 *  - id        稳定事件 ID（由平台 msgId 派生，用于去重 / 幂等消费）
 *  - roomId    直播间 webcast roomId（字符串，避免精度丢失）
 *  - platform  平台标识，当前仅 douyin，为多平台扩展预留
 *  - type      事件语义类型
 *  - ts        事件发生时间（毫秒）
 */

export type Platform = 'douyin' | string;

/** 事件语义类型 */
export type DanmakuEventType =
  | 'chat'      // 弹幕
  | 'gift'      // 礼物
  | 'member'    // 进场
  | 'like'      // 点赞
  | 'follow'    // 关注
  | 'room'        // 房间统计（在线人数等）
  | 'roomStatus'  // 房间状态变更（connecting/live/closed/error/stopped）
  | 'unknown';    // 尚未标准化的原始消息（透传）

/** 直播间用户（标准化） */
export interface DanmakuUser {
  id: string;        // 用户 uid（字符串，避免精度丢失）
  nickname: string;  // 昵称
  avatar?: string;   // 头像 URL（列表中的首个）
  secUid?: string;   // 安全 uid
  payLevel?: number; // 财富等级（抖音消费等级）；消息未携带时缺省
  fansClub?: DanmakuFansClub; // 粉丝团；未加入时缺省
  badges?: string[]; // 名字旁的勋章：直播间会员为 V（月）/ V年（年），其余用勋章文字（粉丝团等级14级勋章）；没有时缺省
}

/** 用户所在粉丝团（抖音 User.fansClub.data） */
export interface DanmakuFansClub {
  name: string;      // 粉丝团名称
  level: number;     // 粉丝团等级
  status?: number;   // 抖音 userFansClubStatus（原样透传，推测为灯牌是否点亮）
  anchorId?: string; // 粉丝团所属主播 uid；一般为本直播间主播，可据此核对
}

/** 基础事件 */
export interface BaseDanmakuEvent {
  id: string;
  roomId: string;
  platform: Platform;
  type: DanmakuEventType;
  ts: number;          // 事件发生时间（平台 createTime，毫秒）
  receivedAt: number;  // 中台接收时间（毫秒）
  user?: DanmakuUser;
  rawMethod?: string;  // 原始平台消息方法名（调试用）
}

/** 弹幕富文本的一段：文字、表情图片（含粉丝团 / 会员表情），或 @某人 */
export type ChatPart =
  | { type: 'text'; text: string }
  | { type: 'emote'; url: string; name?: string; width?: number; height?: number }
  | { type: 'mention'; text: string; userId?: string };

export interface ChatEvent extends BaseDanmakuEvent {
  type: 'chat';
  data: {
    content: string;      // 原始文本（[比心] 等表情为方括号占位符）；纯表情消息可能为空
    parts?: ChatPart[];   // 富文本分段，抖音下发了才有；渲染时优先于 content
    sticker?: boolean;    // 整条消息是一张会员表情 / 大表情（WebcastEmojiChatMessage）
    emojiId?: string;     // 大表情 id（sticker 时）
    screenChat?: boolean; // 飘屏弹幕（WebcastScreenChatMessage / 特权飘屏）
    screenChatType?: number; // 飘屏类型（原始透传）
    priority?: number;    // 飘屏优先级（原始透传）
    privilege?: boolean;  // 特权飘屏（WebcastPrivilegeScreenChatMessage）
    style?: number;       // 特权飘屏样式（原始透传）
  };
}

export interface GiftEvent extends BaseDanmakuEvent {
  type: 'gift';
  data: {
    giftId: string;
    giftName: string;
    giftIcon?: string;       // 礼物图标 URL
    diamondCount?: number;   // 价值（钻石）
    repeatCount?: number;    // 连击次数（本组累计）
    comboCount?: number;     // 连击（主播端口径）
    groupCount?: number;     // 每次送出的数量（礼物组）
    repeatEnd?: boolean;     // 是否连击结束
    groupId?: string;        // 同一次送礼 / 同一组连击共享的 id，用于合并重复推送
    combo?: boolean;         // 该礼物是否可连击
    sendType?: number;       // 抖音送礼类型（原样透传）
    traceId?: string;        // 抖音送礼链路 id（原样透传）
  };
}

export interface MemberEvent extends BaseDanmakuEvent {
  type: 'member';
  data: { memberCount?: number };
}

export interface LikeEvent extends BaseDanmakuEvent {
  type: 'like';
  data: { count?: number; total?: number };
}

export interface FollowEvent extends BaseDanmakuEvent {
  type: 'follow';
  data: { action?: number };
}

export interface RoomEvent extends BaseDanmakuEvent {
  type: 'room';
  data: { total?: number; popularity?: number; totalUser?: number };
}

/** 房间状态变更事件 —— 通知消费端房间采集状态变化 */
export interface RoomStatusEvent extends BaseDanmakuEvent {
  type: 'roomStatus';
  data: {
    /** 房间当前状态：connecting | live | closed | error | stopped */
    status: string;
    /** 状态变更的补充说明（错误信息等） */
    message?: string;
  };
}

export interface UnknownEvent extends BaseDanmakuEvent {
  type: 'unknown';
  data: { method: string; payloadBase64?: string };
}

/** 统一事件联合类型 */
export type DanmakuEvent =
  | ChatEvent
  | GiftEvent
  | MemberEvent
  | LikeEvent
  | FollowEvent
  | RoomEvent
  | RoomStatusEvent
  | UnknownEvent;

/**
 * 事件订阅过滤器：可订阅全部，或按 roomId / type / 用户等级过滤
 *
 * 等级过滤只作用于「已知等级且带 user 的事件」：payLevel 为 0 或缺失表示用户在抖音开启了等级隐藏，
 * 这类用户不参与等级过滤（放行），避免整条事件消失；没有 user 的事件同样不受影响。
 * 钻石过滤只作用于 gift 事件。与 type 组合时全部条件都要满足。
 */
export interface EventFilter {
  roomId?: string;
  type?: DanmakuEventType | DanmakuEventType[];
  /** 财富 / 荣誉等级下限（弹幕名字前那个数字，User.payGrade.level） */
  minPayLevel?: number;
  /** 粉丝团等级下限（User.fansClub.data.level） */
  minFansLevel?: number;
  /** 礼物钻石数下限：仅作用于 gift 事件，缺失按 0 处理 */
  minGiftDiamond?: number;
  /**
   * 设置 minPayLevel 时，是否把「等级隐藏」（payLevel = 0）的用户一并过滤掉。
   * 默认 false = 放行（隐藏等级的弹幕仍然显示）；true = 按 0 级处理，低于阈值即拦。
   */
  excludeHiddenLevel?: boolean;
}

export function eventMatches(ev: DanmakuEvent, filter?: EventFilter): boolean {
  if (!filter) return true;
  if (filter.roomId && filter.roomId !== ev.roomId) return false;
  if (filter.type) {
    const types = Array.isArray(filter.type) ? filter.type : [filter.type];
    if (!types.includes(ev.type)) return false;
  }
  if (ev.user) {
    // 已知等级低于阈值才拦；payLevel = 0 代表用户隐藏了等级，是否放行由 excludeHiddenLevel 决定
    const payLevel = ev.user.payLevel ?? 0;
    if (filter.minPayLevel) {
      if (payLevel === 0) {
        if (filter.excludeHiddenLevel) return false;
      } else if (payLevel < filter.minPayLevel) {
        return false;
      }
    }
    const fansLevel = ev.user.fansClub?.level ?? 0;
    if (filter.minFansLevel && fansLevel > 0 && fansLevel < filter.minFansLevel) return false;
  }
  // 钻石下限只针对礼物：其余事件没有 diamondCount，不该被它筛掉
  if (ev.type === 'gift' && filter.minGiftDiamond && (ev.data.diamondCount ?? 0) < filter.minGiftDiamond) return false;
  return true;
}

/** 解析订阅参数里的数值阈值（等级 / 钻石）：非数字 / ≤0 / 空值一律视为未设置（不过滤） */
export function parseThreshold(raw: unknown): number | undefined {
  if (raw === undefined || raw === null || raw === '') return undefined;
  const n = Number(raw);
  return Number.isFinite(n) && n > 0 ? Math.floor(n) : undefined;
}

/** 解析订阅参数里的布尔开关：'1' / 'true' / 'yes' 视为 true，其余（含空值）为 false */
export function parseFlag(raw: unknown): boolean {
  return ['1', 'true', 'yes'].includes(String(raw ?? '').trim().toLowerCase());
}
