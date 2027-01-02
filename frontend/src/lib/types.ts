export interface Status { date: string; isOnline: boolean; onlineCount: number | null; maxOnline: number | null; version: string | null; staleAfterSeconds?: number; }
export interface GraphPointData { isOnline: boolean; onlineCount: number; date: string; }
export interface GraphServer { id: number; data: GraphPointData[]; }
export interface Server {
  id: number; name: string; ip: string; port: string;
  icon: string | null; link: string | null; telegram: string | null;
  discord: string | null; youtube: string | null; description: string | null;
  uptime?: { days: number; percent: number | null; coverage: number };
  statuses: Status[];
}
export interface HistoryHour { start: string; checked: boolean; peak: number | null; average: number | null; }
export interface HistoryDay { date: string; percent: number | null; downSeconds: number; peak: number | null; average: number | null; }
export interface HistoryPeriod { days: number; percent: number | null; coverage: number; outages: number; downSeconds: number; }
export interface Outage { reason: string; startedAt: string; endedAt: string | null; }
export interface ServerHistory { id: number; week: HistoryPeriod; month: HistoryPeriod; hours: HistoryHour[]; days: HistoryDay[]; outages: Outage[]; }
export interface ParsedServer extends Server { graph: GraphServer; }
