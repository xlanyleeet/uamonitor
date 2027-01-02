import { writable } from 'svelte/store';
import type { Status } from './types.ts';
export interface User { id: string; username: string; name: string; admin: boolean; mainAdmin: boolean; }
export interface Me { enabled: boolean; user: User | null; }
export interface ManagedServer {
  id: number; name: string; description: string; link: string; telegram: string; discord: string; youtube: string;
  ip: string; port: string; hidden: boolean; hasIcon: boolean; ownerID: string; ownerName: string; status: Status | null;
}
export interface AlertState { enabled: boolean; rejected: boolean; }
export const applicationLabel: Record<string, string> = { pending: 'Очікує перевірки', approved: 'Схвалено', rejected: 'Відхилено', expired: 'Термін розгляду минув' };
// null until the first answer, so the header does not flash a wrong button.
export const me = writable<Me | null>(null);
export async function loadMe(): Promise<void> {
  try {
    const response = await fetch('/api/me', { cache: 'no-store', signal: AbortSignal.timeout(10000) });
    if (response.ok) me.set(await response.json());
  } catch { /* The header simply stays without the button; pages report their own errors. */ }
}
export class RequestError extends Error {
  status: number;
  constructor(status: number, message: string) { super(message); this.status = status; }
}
export async function request<T>(path: string, method = 'GET', body?: unknown): Promise<T> {
  let response: Response;
  try {
    response = await fetch('/api/' + path, {
      method, cache: 'no-store', signal: AbortSignal.timeout(15000),
      ...(body === undefined ? {} : { headers: { 'Content-Type': 'application/json' }, body: JSON.stringify(body) })
    });
  } catch { throw new RequestError(0, 'Немає зв’язку із сервером. Спробуйте ще раз.'); }
  const result = await response.json().catch(() => ({}));
  if (!response.ok) {
    if (response.status === 401) void loadMe();
    throw new RequestError(response.status, result.message && response.status !== 429 ? result.message : response.status === 429 ? 'Забагато запитів. Зачекайте хвилину.' : 'Не вдалося виконати запит.');
  }
  return result as T;
}
