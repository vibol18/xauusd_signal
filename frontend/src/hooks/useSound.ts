import { useCallback, useEffect, useRef } from 'react';
import type { Direction, Signal } from '@/types';
import { alertMessage } from '@/lib/format';
import { useStore } from '@/store/useStore';

interface WebkitWindow extends Window {
  webkitAudioContext?: typeof AudioContext;
}

function getAudioContextConstructor(): typeof AudioContext | undefined {
  return window.AudioContext ?? (window as WebkitWindow).webkitAudioContext;
}

/** Short two-tone confirmation beep; bullish is higher pitched than bearish. */
export function useSound() {
  const contextRef = useRef<AudioContext | null>(null);

  useEffect(() => {
    const unlock = () => {
      const Ctor = getAudioContextConstructor();
      if (!Ctor) return;
      try {
        if (!contextRef.current || contextRef.current.state === 'closed') {
          contextRef.current = new Ctor();
        }
        if (contextRef.current.state === 'suspended') {
          void contextRef.current.resume();
        }
      } catch {
        /* ignore autoplay errors until next gesture */
      }
    };
    window.addEventListener('pointerdown', unlock, { passive: true });
    window.addEventListener('keydown', unlock, { passive: true });
    return () => {
      window.removeEventListener('pointerdown', unlock);
      window.removeEventListener('keydown', unlock);
      const context = contextRef.current;
      if (context && context.state !== 'closed') void context.close();
      contextRef.current = null;
    };
  }, []);

  const playSignalBeep = useCallback((direction: Direction) => {
    if (!useStore.getState().prefs.channels.browserSound) return;
    const Ctor = getAudioContextConstructor();
    if (!Ctor) return;
    try {
      let context = contextRef.current;
      if (!context || context.state === 'closed') {
        context = new Ctor();
        contextRef.current = context;
      }
      if (context.state === 'suspended') void context.resume();
      const audio = context;
      const now = audio.currentTime;
      const base = direction === 'BUY' ? 880 : 330;
      [0, 0.13].forEach((offset, index) => {
        const oscillator = audio.createOscillator();
        const gain = audio.createGain();
        oscillator.type = 'sine';
        oscillator.frequency.setValueAtTime(base * (index === 0 ? 1 : 1.25), now + offset);
        gain.gain.setValueAtTime(0.0001, now + offset);
        gain.gain.exponentialRampToValueAtTime(0.11, now + offset + 0.015);
        gain.gain.exponentialRampToValueAtTime(0.0001, now + offset + 0.12);
        oscillator.connect(gain).connect(audio.destination);
        oscillator.start(now + offset);
        oscillator.stop(now + offset + 0.13);
      });
    } catch {
      /* audio is a nice-to-have, never block the UI */
    }
  }, []);

  return { playSignalBeep };
}

function urlBase64ToUint8Array(base64: string): Uint8Array {
  const padding = '='.repeat((4 - (base64.length % 4)) % 4);
  const raw = atob(`${base64}${padding}`);
  const bytes = new Uint8Array(raw.length);
  for (let i = 0; i < raw.length; i++) bytes[i] = raw.charCodeAt(i);
  return bytes;
}

/** No-op unless a service worker, PushManager and a VAPID key are all available. */
export async function subscribeWebPush(vapidPublicKey?: string): Promise<PushSubscription | null> {
  if (!vapidPublicKey || !('serviceWorker' in navigator) || !('PushManager' in window)) return null;
  if (!('Notification' in window) || Notification.permission !== 'granted') return null;
  try {
    let registration = await navigator.serviceWorker.getRegistration();
    if (!registration) registration = await navigator.serviceWorker.register('/sw.js');
    return await registration.pushManager.subscribe({
      userVisibleOnly: true,
      applicationServerKey: urlBase64ToUint8Array(vapidPublicKey) as BufferSource,
    });
    // TODO(backend): POST the subscription JSON to /api/v1/alerts/web-push once exposed.
  } catch {
    return null;
  }
}

export async function requestNotificationPermission(): Promise<NotificationPermission | 'unsupported'> {
  if (!('Notification' in window)) return 'unsupported';
  try {
    return await Notification.requestPermission();
  } catch {
    return 'unsupported';
  }
}

/** Shows a local browser notification when permission has been granted. */
export function notifySignal(signal: Signal): void {
  if ('Notification' in window && Notification.permission === 'granted') {
    try {
      new Notification(`${signal.direction} ${signal.symbol} · ${signal.timeframe}`, {
        body: alertMessage(signal),
      });
    } catch {
      /* some browsers require a service worker; the toast still works */
    }
  }
}

/** Local-only preview: never calls the backend or any alert channel. */
export function previewAlert(signal: Signal): string {
  const body = alertMessage(signal);
  notifySignal(signal);
  return body;
}
