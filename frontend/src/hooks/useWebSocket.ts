import { useEffect, useRef, useState } from 'react';
import type { SubscribeMessage, Timeframe, WSMessage, WSStatus } from '@/types';
import { isObj, normalizeCandle, normalizeMarketStatus, normalizeNoTrade, normalizeSignal, normalizeTick, num, str } from '@/lib/normalize';
import { WS_URL } from '@/lib/api';

type MessageListener = (message: WSMessage) => void;
type StatusListener = (status: WSStatus) => void;

const HEARTBEAT_INTERVAL_MS = 25_000;
const STALE_AFTER_MS = 70_000;
const MAX_BACKOFF_MS = 30_000;

/**
 * One socket for the whole app. Reconnects use exponential backoff (1s → 30s)
 * with jitter; heartbeats and visibility changes force an early reconnect.
 */
class SocketManager {
  private socket: WebSocket | null = null;
  private readonly messageListeners = new Set<MessageListener>();
  private readonly statusListeners = new Set<StatusListener>();
  private status: WSStatus = 'closed';
  private timeframes: Timeframe[] = ['M15'];
  private attempts = 0;
  private retryTimer: number | null = null;
  private heartbeatTimer: number | null = null;
  private generation = 0;
  private refs = 0;
  private lastTs = 0;
  private lastActivity = Date.now();
  private readonly onVisibility = (): void => {
    if (document.visibilityState !== 'visible') return;
    if (this.status === 'open' && Date.now() - this.lastActivity < STALE_AFTER_MS) return;
    this.attempts = 0;
    this.teardownSocket();
    this.connect();
  };

  getStatus(): WSStatus {
    return this.status;
  }

  addMessageListener(listener: MessageListener): () => void {
    this.messageListeners.add(listener);
    return () => { this.messageListeners.delete(listener); };
  }

  addStatusListener(listener: StatusListener): () => void {
    this.statusListeners.add(listener);
    return () => { this.statusListeners.delete(listener); };
  }

  setTimeframes(timeframes: Timeframe[]): void {
    const next = Array.from(new Set(timeframes));
    if (next.length === this.timeframes.length && next.every((tf, i) => tf === this.timeframes[i])) return;
    this.timeframes = next;
    this.send({ type: 'subscribe', timeframes: next } satisfies SubscribeMessage);
  }

  acquire(): void {
    this.refs += 1;
    if (this.refs === 1) {
      document.addEventListener('visibilitychange', this.onVisibility);
      this.connect();
    }
  }

  release(): void {
    this.refs = Math.max(0, this.refs - 1);
    if (this.refs > 0) return;
    document.removeEventListener('visibilitychange', this.onVisibility);
    this.teardownSocket();
    this.clearRetry();
    this.setStatus('closed');
  }

  private setStatus(status: WSStatus): void {
    if (this.status === status) return;
    this.status = status;
    this.statusListeners.forEach((listener) => listener(status));
  }

  private getUrl(): string {
    const protocol = window.location.protocol === 'https:' ? 'wss:' : 'ws:';
    if (WS_URL) {
      if (WS_URL.startsWith('//')) return `${protocol}${WS_URL}`;
      return WS_URL.replace(/\/$/, '');
    }
    // Same-origin by default: nginx proxies /ws to the Go hub.
    return `${protocol}//${window.location.host}/ws`;
  }

  private connect(): void {
    if (this.refs === 0) return;
    if (this.socket && (this.socket.readyState === WebSocket.OPEN || this.socket.readyState === WebSocket.CONNECTING)) return;
    this.clearRetry();
    this.setStatus('connecting');
    const generation = ++this.generation;

    let socket: WebSocket;
    try {
      socket = new WebSocket(this.getUrl());
    } catch {
      this.scheduleReconnect();
      return;
    }
    this.socket = socket;

    socket.onopen = () => {
      if (generation !== this.generation) return;
      this.attempts = 0;
      this.lastActivity = Date.now();
      this.setStatus('open');
      this.send({ type: 'subscribe', timeframes: this.timeframes } satisfies SubscribeMessage);
      this.startHeartbeat();
    };

    socket.onmessage = (event: MessageEvent) => {
      if (generation !== this.generation) return;
      this.lastActivity = Date.now();
      const message = this.parse(typeof event.data === 'string' ? event.data : '');
      if (!message) return;
      if ((message.type === 'price' || message.type === 'tick') && message.ts < this.lastTs - 5000) return;
      if (message.type === 'price' || message.type === 'tick') {
        this.lastTs = Math.max(this.lastTs, message.ts);
      }
      this.messageListeners.forEach((listener) => listener(message));
    };

    socket.onclose = () => {
      if (generation !== this.generation) return;
      this.socket = null;
      this.stopHeartbeat();
      this.setStatus('closed');
      this.scheduleReconnect();
    };

    socket.onerror = () => {
      // onclose always follows; reconnect is handled there.
      if (generation === this.generation) this.setStatus('closed');
    };
  }

  private parse(raw: string): WSMessage | null {
    let value: unknown;
    try {
      value = JSON.parse(raw);
    } catch {
      return null;
    }
    if (!isObj(value)) return null;
    const type = str(value.type).toLowerCase();
    const rawTs = num(value.ts);
    const ts = rawTs > 1e12 ? rawTs : Date.now();

    switch (type) {
      case 'tick': {
        const data = normalizeTick(value.data);
        return data ? { type: 'tick', data, ts } : null;
      }
      case 'price': {
        const data = normalizeMarketStatus(value.data);
        return data ? { type: 'price', data, ts } : null;
      }
      case 'candle': {
        const data = normalizeCandle(value.data);
        return data ? { type: 'candle', data, ts } : null;
      }
      case 'signal': {
        const data = normalizeSignal(value.data);
        return data ? { type: 'signal', data, ts } : null;
      }
      case 'notrade':
      case 'no_trade': {
        const data = normalizeNoTrade(value.data);
        return data ? { type: 'noTrade', data, ts } : null;
      }
      case 'heartbeat':
        return { type: 'heartbeat', data: value.data, ts };
      default:
        return null;
    }
  }

  private send(payload: SubscribeMessage | { type: 'heartbeat'; ts: number }): void {
    if (this.socket?.readyState !== WebSocket.OPEN) return;
    try {
      this.socket.send(JSON.stringify(payload));
    } catch {
      /* socket is closing */
    }
  }

  private startHeartbeat(): void {
    this.stopHeartbeat();
    this.heartbeatTimer = window.setInterval(() => {
      if (this.socket?.readyState !== WebSocket.OPEN) {
        this.teardownSocket();
        this.connect();
        return;
      }
      if (Date.now() - this.lastActivity > STALE_AFTER_MS) {
        this.attempts = 0;
        this.teardownSocket();
        this.connect();
        return;
      }
      this.send({ type: 'heartbeat', ts: Date.now() });
    }, HEARTBEAT_INTERVAL_MS);
  }

  private stopHeartbeat(): void {
    if (this.heartbeatTimer !== null) {
      window.clearInterval(this.heartbeatTimer);
      this.heartbeatTimer = null;
    }
  }

  private clearRetry(): void {
    if (this.retryTimer !== null) {
      window.clearTimeout(this.retryTimer);
      this.retryTimer = null;
    }
  }

  private scheduleReconnect(): void {
    if (this.refs === 0 || this.retryTimer !== null) return;
    const base = Math.min(MAX_BACKOFF_MS, 1000 * 2 ** this.attempts);
    const delay = Math.round(base * (0.85 + Math.random() * 0.3));
    this.attempts = Math.min(this.attempts + 1, 10);
    this.retryTimer = window.setTimeout(() => {
      this.retryTimer = null;
      this.connect();
    }, delay);
  }

  private teardownSocket(): void {
    this.generation += 1; // invalidate stale handlers
    const socket = this.socket;
    this.socket = null;
    this.stopHeartbeat();
    if (socket) {
      socket.onopen = null;
      socket.onmessage = null;
      socket.onclose = null;
      socket.onerror = null;
      if (socket.readyState === WebSocket.OPEN || socket.readyState === WebSocket.CONNECTING) socket.close();
    }
  }
}

const manager = new SocketManager();

interface UseWebSocketOptions {
  timeframes: Timeframe[];
  onMessage?: (message: WSMessage) => void;
  /** When false, no socket is opened (e.g. read-only demo mode). */
  enabled?: boolean;
}

export interface UseWebSocketResult {
  status: WSStatus;
}

export function useWebSocket({ timeframes, onMessage, enabled = true }: UseWebSocketOptions): UseWebSocketResult {
  const [status, setStatus] = useState<WSStatus>(() => manager.getStatus());
  const onMessageRef = useRef(onMessage);
  onMessageRef.current = onMessage;
  const tfKey = timeframes.join(',');

  useEffect(() => {
    if (!enabled) return;
    const offStatus = manager.addStatusListener(setStatus);
    const offMessage = manager.addMessageListener((message) => {
      onMessageRef.current?.(message);
    });
    manager.acquire();
    return () => {
      offStatus();
      offMessage();
      manager.release();
    };
  }, [enabled]);

  useEffect(() => {
    if (enabled) manager.setTimeframes(tfKey ? (tfKey.split(',') as Timeframe[]) : []);
  }, [tfKey, enabled]);

  return { status };
}
