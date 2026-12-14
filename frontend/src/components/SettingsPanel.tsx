import { useState } from 'react';
import { BellRing, Check, Info, Settings2, TestTube2 } from 'lucide-react';
import { TIMEFRAMES, type AlertChannel, type SignalLevel, type Timeframe } from '@/types';
import { previewAlert, requestNotificationPermission, subscribeWebPush } from '@/hooks/useSound';
import { formatConfidence } from '@/lib/format';
import { useStore } from '@/store/useStore';

const CHANNELS: Array<{ key: AlertChannel; label: string; description: string }> = [
  { key: 'browserSound', label: 'Browser sound', description: 'Two-tone beep when a new signal arrives' },
  { key: 'webPush', label: 'Web Push', description: 'Desktop notification via service worker' },
  { key: 'telegram', label: 'Telegram', description: 'Server-side bot delivery (configured in backend)' },
  { key: 'discord', label: 'Discord', description: 'Server-side webhook delivery' },
  { key: 'email', label: 'Email', description: 'Server-side SMTP delivery' },
];

const ALERT_LEVELS: Array<{ key: SignalLevel; label: string }> = [
  { key: 'STRONG', label: 'STRONG' },
  { key: 'MEDIUM', label: 'MEDIUM' },
  { key: 'EARLY', label: 'EARLY / WATCH' },
];

export function SettingsPanel() {
  const prefs = useStore((state) => state.prefs);
  const setPrefs = useStore((state) => state.setPrefs);
  const alertPrefs = useStore((state) => state.alertPreferences);
  const setAlertPrefs = useStore((state) => state.setAlertPreferences);
  const settings = useStore((state) => state.settings);
  const signals = useStore((state) => state.signals);
  const pushToast = useStore((state) => state.pushToast);
  const [preview, setPreview] = useState('');
  const [pushNote, setPushNote] = useState('');

  const toggleTimeframe = (tf: Timeframe) => {
    const enabled = prefs.enabledTimeframes.includes(tf);
    setPrefs({
      ...prefs,
      enabledTimeframes: enabled
        ? prefs.enabledTimeframes.filter((item) => item !== tf)
        : [...prefs.enabledTimeframes, tf],
    });
  };

  const toggleChannel = async (channel: AlertChannel) => {
    const enabled = !prefs.channels[channel];
    if (channel === 'webPush' && enabled) {
      const permission = await requestNotificationPermission();
      if (permission === 'granted') {
        const subscription = await subscribeWebPush(settings.vapidPublicKey);
        setPushNote(subscription ? 'Web Push subscription active.' : 'VAPID key or service worker unavailable — browser notifications still enabled.');
      } else {
        setPushNote('Notification permission denied. Enable it in your browser settings.');
      }
    }
    setPrefs({ ...prefs, channels: { ...prefs.channels, [channel]: enabled } });
  };

  const testAlert = () => {
    const signal = signals[0];
    if (!signal) {
      setPreview('No live signal is available to preview.');
      return;
    }
    const body = previewAlert(signal);
    setPreview(body);
    pushToast({ title: 'Test alert preview', body: `${signal.direction} ${signal.timeframe} · ${formatConfidence(signal.confidence)}`, tone: signal.direction === 'BUY' ? 'bull' : 'bear' });
  };

  return (
    <div className="mx-auto max-w-3xl space-y-4">
      <div className="flex items-center justify-between gap-3">
        <div>
          <h1 className="text-lg font-semibold text-fg">Alert settings</h1>
          <p className="text-xs text-muted">Preferences are stored locally in this browser.</p>
        </div>
        <Settings2 size={20} className="text-gold" />
      </div>

      <section className="panel p-4 sm:p-5">
        <h2 className="text-sm font-semibold text-fg">Signal filters</h2>
        <p className="mt-1 text-xs text-muted">Only notify for enabled timeframes and confidence at or above the threshold.</p>

        <div className="mt-4 flex flex-wrap gap-2">
          {TIMEFRAMES.map((tf) => {
            const active = prefs.enabledTimeframes.includes(tf);
            return (
              <button key={tf} type="button" onClick={() => toggleTimeframe(tf)} aria-pressed={active}
                className={`inline-flex min-w-[3.5rem] items-center justify-center gap-1 rounded-lg border px-3 py-1.5 font-mono text-xs font-semibold transition-colors ${
                  active ? 'border-gold/50 bg-gold/15 text-gold' : 'border-line bg-elevated text-muted hover:text-fg'
                }`}>
                {active && <Check size={12} />}{tf}
              </button>
            );
          })}
        </div>

        <div className="mt-5">
          <div className="flex items-center justify-between text-xs">
            <label htmlFor="min-confidence" className="font-medium text-fg">Minimum confidence</label>
            <span className="font-mono font-bold text-gold">{formatConfidence(alertPrefs.minConfidence)}</span>
          </div>
          <input
            id="min-confidence"
            type="range"
            min={40}
            max={95}
            step={1}
            value={alertPrefs.minConfidence}
            onChange={(event) => setAlertPrefs({ ...alertPrefs, minConfidence: Number(event.target.value) })}
            className="mt-3 w-full accent-gold"
          />
          <div className="mt-1 flex justify-between font-mono text-[10px] text-muted"><span>40%</span><span>95%</span></div>
          <p className="mt-2 text-[11px] text-muted">
            Server thresholds: confluence ≥ {settings.minConfluence}% · ML ≥ {settings.minMlConfidence}% · news block {settings.newsBlockMinutes} min.
          </p>
        </div>
      </section>

      <section className="panel p-4 sm:p-5">
        <h2 className="text-sm font-semibold text-fg">Alert delivery channels</h2>
        <div className="mt-3 divide-y divide-line">
          {CHANNELS.map((channel) => {
            const enabled = prefs.channels[channel.key];
            return (
              <label key={channel.key} className="flex cursor-pointer items-center justify-between gap-3 py-3">
                <span>
                  <span className="block text-xs font-medium text-fg">{channel.label}</span>
                  <span className="block text-[11px] text-muted">{channel.description}</span>
                </span>
                <button
                  type="button"
                  role="switch"
                  aria-checked={enabled}
                  onClick={() => void toggleChannel(channel.key)}
                  className={`relative h-6 w-11 shrink-0 rounded-full border transition-colors ${enabled ? 'border-gold/60 bg-gold/30' : 'border-line bg-elevated'}`}
                >
                  <span className={`absolute top-0.5 h-4.5 w-4.5 rounded-full bg-fg transition-all ${enabled ? 'left-[22px]' : 'left-0.5'}`} style={{ height: 18, width: 18 }} />
                </button>
              </label>
            );
          })}
        </div>
        {pushNote && <p className="mt-2 text-[11px] text-info">{pushNote}</p>}
        <p className="mt-2 flex items-start gap-1.5 text-[10px] leading-snug text-muted">
          <Info size={12} className="mt-0.5 shrink-0" />
          Telegram, Discord and email recipients are provisioned server-side; these switches control which channels the backend should target for this account.
        </p>
      </section>

      <section className="panel p-4 sm:p-5">
        <h2 className="text-sm font-semibold text-fg">Alert signal levels</h2>
        <p className="mt-1 text-xs text-muted">Notify for these signal levels and timeframes.</p>

        <div className="grid grid-cols-2 gap-4 mt-3">
          {ALERT_LEVELS.map(({ key, label }) => (
            <div key={key} className="space-y-3">
              <label className="font-mono text-[10px] text-fg">
                {label}
                <input
                  type="checkbox"
                  checked={alertPrefs.signalLevels.includes(key)}
                  onChange={(e) => setAlertPrefs({
                    ...alertPrefs,
                    signalLevels: e.target.checked
                      ? [...alertPrefs.signalLevels, key]
                      : alertPrefs.signalLevels.filter((l) => l !== key),
                  })}/>
              </label>
              <div className="grid grid-cols-3 gap-2">
                {TIMEFRAMES.map((tf) => {
                  const enabled = alertPrefs.enabledTimeframesForLevels[key]?.includes(tf);
                  return (
                    <label key={tf} className="inline-flex items-center gap-1 text-[10px]">
                      <input
                        type="checkbox"
                        checked={enabled}
                        onChange={(e) =>
                          setAlertPrefs({
                            ...alertPrefs,
                            enabledTimeframesForLevels: {
                              ...alertPrefs.enabledTimeframesForLevels,
                              [key]: e.target.checked
                                ? [...(alertPrefs.enabledTimeframesForLevels[key] ?? []), tf]
                                : (alertPrefs.enabledTimeframesForLevels[key] ?? []).filter(
                                    (t) => t !== tf,
                                  ),
                            },
                          })}
                        />
                      {tf}
                    </label>
                  );
                })}
              </div>
            </div>
          ))}
        </div>

        <div className="mt-5">
          <div className="flex items-center justify-between text-xs">
            <label htmlFor="level-min-confidence" className="font-medium text-fg">Minimum confidence</label>
            <span className="font-mono font-bold text-gold">{formatConfidence(alertPrefs.minConfidence)}</span>
          </div>
          <input
            id="level-min-confidence"
            type="range"
            min={40}
            max={95}
            step={1}
            value={alertPrefs.minConfidence}
            onChange={(event) => setAlertPrefs({ ...alertPrefs, minConfidence: Number(event.target.value) })}
            className="mt-3 w-full accent-gold"
          />
          <div className="mt-1 flex justify-between font-mono text-[10px] text-muted"><span>40%</span><span>95%</span></div>
          <p className="mt-2 text-[11px] text-muted">
            Server thresholds: confluence ≥ {settings.minConfluence}% · ML ≥ {settings.minMlConfidence}% · news block {settings.newsBlockMinutes} min.
          </p>
        </div>
      </section>

      <section className="panel p-4 sm:p-5">
        <h2 className="text-sm font-semibold text-fg">Test alert</h2>
        <p className="mt-1 text-xs text-muted">Local-only preview of the exact alert body. No backend calls are made.</p>
        <button type="button" onClick={testAlert} disabled={!signals.length}
          className="mt-3 inline-flex items-center gap-2 rounded-lg border border-gold/40 bg-gold/15 px-4 py-2 text-xs font-semibold text-gold transition-colors hover:bg-gold/25 disabled:cursor-not-allowed disabled:opacity-50">
          <TestTube2 size={14} /> <BellRing size={14} /> Test alert
        </button>
        {preview && (
          <pre className="thin-scrollbar mt-3 overflow-x-auto rounded-xl border border-line bg-elevated/60 p-3 font-mono text-[11px] leading-relaxed text-fg">
            {preview}
          </pre>
        )}
      </section>
    </div>
  );
}