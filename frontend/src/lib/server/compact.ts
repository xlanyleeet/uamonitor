import { createHash } from 'node:crypto';
import type { GraphPointData, Server } from '../types.ts';

// Icons are up to 64 KB each: send a cacheable URL instead of the data. The hash changes with the icon.
export function withIconURL<T extends Server>(server: T): T {
  const icon = server.icon ? '/icons/' + server.id + '?v=' + createHash('sha256').update(server.icon).digest('hex').slice(0, 16) : null;
  return { ...server, icon };
}

// A list sparkline does not need every poll. The busiest point of each group keeps the peak.
export function compactHistory(points: GraphPointData[], limit = 48): GraphPointData[] {
  if (points.length <= limit) return points;
  const size = Math.ceil(points.length / limit);
  const result: GraphPointData[] = [];
  for (let i = 0; i < points.length; i += size) {
    result.push(points.slice(i, i + size).reduce((best, point) => point.onlineCount > best.onlineCount ? point : best));
  }
  return result;
}
