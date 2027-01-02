import type { Server, Status } from './types.ts';
export type ServerState = 'online' | 'offline' | 'stale' | 'unknown';
export const stateLabel: Record<ServerState, string> = { online: 'Онлайн', offline: 'Офлайн', stale: 'Застарілі дані', unknown: 'Ще не перевірено' };
export function serverState(status: Status | undefined, now = Date.now()): ServerState {
  if (!status) return 'unknown';
  if (now - Date.parse(status.date) > (status.staleAfterSeconds ?? 1200) * 1000) return 'stale';
  return status.isOnline ? 'online' : 'offline';
}
export function address(server: Pick<Server, 'ip' | 'port'>): string {
  const host = server.ip.includes(':') ? '[' + server.ip + ']' : server.ip;
  return host + (server.port === '25565' ? '' : ':' + server.port);
}
export function iconURL(icon: string | null): string {
  return icon?.startsWith('/icons/') ? icon : '/favicon.png';
}
export function httpURL(value: string | null): string | null {
  if (!value) return null;
  try { const u = new URL(value); return ['http:', 'https:'].includes(u.protocol) && !u.username && !u.password ? u.href : null; } catch { return null; }
}
export function timeLabel(value: string, full = false): string {
  return new Date(value).toLocaleString('uk-UA', { timeZone: 'Europe/Kyiv', ...(full ? { day: '2-digit', month: '2-digit' } : {}), hour: '2-digit', minute: '2-digit' });
}
// Never rounds an imperfect result up to 100%.
export function percentLabel(value: number): string {
  return (value < 100 ? Math.min(value, 99.99) : value).toLocaleString('uk-UA', { maximumFractionDigits: 2 }) + '%';
}
export function durationLabel(seconds: number): string {
  const minutes = Math.round(seconds / 60);
  if (minutes < 1) return 'менше хвилини';
  if (minutes < 60) return minutes + ' хв';
  if (minutes < 1440) return Math.floor(minutes / 60) + ' год' + (minutes % 60 ? ' ' + minutes % 60 + ' хв' : '');
  const hours = Math.floor(minutes / 60) % 24;
  return Math.floor(minutes / 1440) + ' дн' + (hours ? ' ' + hours + ' год' : '');
}
const outageReasons: Record<string, string> = {
  dns: 'Адресу не знайдено (DNS)', timeout: 'Сервер не відповідав (тайм-аут)', refused: 'З’єднання відхилено, порт закритий',
  unreachable: 'Немає маршруту до сервера', closed: 'Сервер розірвав з’єднання', invalid: 'Некоректна відповідь сервера'
};
export function reasonLabel(reason: string): string {
  return Object.hasOwn(outageReasons, reason) ? outageReasons[reason] : 'Причину не зафіксовано';
}
// The smallest round maximum that fits the peak and splits into two whole halves.
export function axisMax(peak: number): number {
  if (peak <= 10) return Math.max(2, Math.ceil(peak / 2) * 2);
  for (let scale = 1; ; scale *= 10) for (const step of [12, 16, 20, 30, 40, 50, 60, 80, 100]) if (peak <= step * scale) return step * scale;
}
