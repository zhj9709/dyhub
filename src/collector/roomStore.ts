/**
 * 房间列表持久化
 *
 * 只记住「房间列表」本身（房号 / 所属账号 / 主播信息），不记住运行状态：
 * 进程重启后这些房间以「已停止」回到控制台列表，由用户手动点「连接」恢复采集，
 * 不会在启动时自动打开浏览器页面（避免重启即批量开页面吃资源 / 触发风控）。
 * 只有 DELETE /api/rooms/:roomId 才会真正把房间从列表里删掉。
 *
 * 存储：data/rooms.json（data/ 已在 .gitignore 中，与 accounts/ 同级）
 */

import { readFileSync, writeFileSync, mkdirSync, renameSync, existsSync } from 'node:fs';
import { join, dirname } from 'node:path';
import type { RoomMeta } from './roomMeta.js';

const ROOMS_FILE = join(process.cwd(), 'data', 'rooms.json');

export interface RoomRecord {
  roomId: string;
  /** 所属账号 ID；账号已被删除时恢复阶段会丢弃 */
  accountId?: string;
  /** 主播信息快照，重启后列表仍能显示昵称 / 头像，不必重新抓页面 */
  meta?: RoomMeta | null;
  /** 最近一次写入时间，恢复后作为「已停止」的起始时间 */
  updatedAt: number;
}

interface RoomsFile {
  version: 1;
  rooms: RoomRecord[];
}

/** 读取房间列表；文件缺失 / 损坏一律按空列表处理，不影响启动 */
export function loadRooms(): RoomRecord[] {
  try {
    if (!existsSync(ROOMS_FILE)) return [];
    const data = JSON.parse(readFileSync(ROOMS_FILE, 'utf8')) as RoomsFile;
    if (!data || !Array.isArray(data.rooms)) return [];
    return data.rooms.filter(
      (r): r is RoomRecord => !!r && typeof r.roomId === 'string' && r.roomId.length > 0,
    );
  } catch (err) {
    console.warn(`[dyhub] 房间列表读取失败，按空列表启动: ${(err as Error).message}`);
    return [];
  }
}

/** 写入房间列表：先写临时文件再 rename，避免进程中断留下半截 JSON */
export function saveRooms(rooms: RoomRecord[]): void {
  try {
    mkdirSync(dirname(ROOMS_FILE), { recursive: true });
    const tmp = `${ROOMS_FILE}.tmp`;
    writeFileSync(tmp, JSON.stringify({ version: 1, rooms } satisfies RoomsFile, null, 2));
    renameSync(tmp, ROOMS_FILE);
  } catch (err) {
    console.warn(`[dyhub] 房间列表写入失败: ${(err as Error).message}`);
  }
}

/** 房间列表文件路径（日志 / 排查用） */
export function roomsFilePath(): string {
  return ROOMS_FILE;
}
