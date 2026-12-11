import { useEffect, useMemo, useState } from 'react';
import { AlertTriangle, CalendarClock, Radio } from 'lucide-react';
import { type EconomicEvent, type Impact } from '@/types';
import { countdown, formatDateTime, formatTime } from '@/lib/format';
import { useStore } from '@/store/useStore';

const IMPACT_STYLE: Record<Impact, string> = {
  high: 'border-bear/40 bg-bear/10 text-bear',
  medium: 'border-warn/40 bg-warn/10 text-warn',
  low: 'border-line bg-elevated text-muted',
};

export function EconomicCalendar() {
  const events = useStore((state) => state.calendar);
  const newsBlockMinutes = useStore((state) => state.settings.newsBlockMinutes);
  const [now, setNow] = useState(() => Math.floor(Date.now() / 1000));

  useEffect(() => {
    const timer = window.setInterval(() => setNow(Math.floor(Date.now() / 1000)), 1000);
    return () => window.clearInterval(timer);
  }, []);

  const upcoming = useMemo(
    () => events.filter((event) => event.time >= now - 120).sort((a, b) => a.time - b.time),
    [events, now],
  );
  const visible = upcoming.filter((event) => event.impact === 'high' || event.impact === 'medium').slice(0, 8);
  const blocking = upcoming.find((event) => event.impact === 'high' && event.time > now && event.time - now <= newsBlockMinutes * 60);

  return (
    <section className="panel">
      <header className="flex items-center justify-between border-b border-line px-3 py-2.5 sm:px-4">
        <div className="flex items-center gap-2">
          <CalendarClock size={15} className="text-info" />
          <h2 className="text-sm font-semibold text-fg">Economic calendar</h2>
        </div>
        <span className="font-mono text-[10px] text-muted">{visible.length} upcoming</span>
      </header>

      {blocking && (
        <div className="m-3 flex items-start gap-2 rounded-lg border border-bear/50 bg-bear/15 px-3 py-2.5 animate-fade-in sm:m-4" role="alert">
          <AlertTriangle size={16} className="mt-0.5 shrink-0 text-bear" />
          <div>
            <p className="text-xs font-bold text-bear">High-impact news block active</p>
            <p className="mt-0.5 text-[11px] leading-snug text-fg">
              {blocking.title} ({blocking.currency}) in {countdown(blocking.time, now)}. New signals are suppressed for {newsBlockMinutes} min.
            </p>
          </div>
        </div>
      )}

      <div className="p-3 sm:p-4">
        {!visible.length ? (
          <div className="flex h-32 flex-col items-center justify-center gap-2 text-muted">
            <Radio size={24} className="opacity-50" />
            <p className="text-sm">No upcoming high/medium events.</p>
          </div>
        ) : (
          <ul className="space-y-2">
            {visible.map((event: EconomicEvent) => {
              const delta = event.time - now;
              return (
                <li key={event.id ?? `${event.time}-${event.title}`} className="flex items-center gap-3 rounded-lg border border-line bg-elevated/40 px-3 py-2">
                  <div className="w-16 shrink-0 text-center">
                    <p className="font-mono text-xs font-semibold text-fg">{formatTime(event.time)}</p>
                    <p className="text-[9px] text-muted">UTC</p>
                  </div>
                  <div className="min-w-0 flex-1">
                    <p className="truncate text-xs font-medium text-fg">{event.title}</p>
                    <p className="font-mono text-[10px] text-muted">{event.currency} · {formatDateTime(event.time)}</p>
                  </div>
                  <span className={`shrink-0 rounded-md border px-1.5 py-0.5 text-[9px] font-bold uppercase ${IMPACT_STYLE[event.impact]}`}>
                    {event.impact}
                  </span>
                  <span className={`w-16 shrink-0 text-right font-mono text-[11px] font-semibold ${delta <= 0 ? 'text-bear' : delta <= newsBlockMinutes * 60 ? 'text-warn' : 'text-muted'}`}>
                    {delta <= 0 ? 'elapsed' : countdown(event.time, now)}
                  </span>
                </li>
              );
            })}
          </ul>
        )}
      </div>
    </section>
  );
}
