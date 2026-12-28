import React, { useState, useEffect } from "react";
import { Signal } from "@/types";
import { getSignals } from "@/lib/api";

export interface DebugSignal {
  id: string;
  symbol: string;
  direction: string;
  timeframe: string;
  entry: number;
  sl: number;
  tp1: number;
  tp2: number;
  tp3: number;
  rr: number;
  confidence: number;
  confluence: number;
  mlBuy: number;
  mlSell: number;
  mlNoTrade: number;
  signalLevel: string;
  status: string;
  reasons: string[];
  whyNot: string[];
}

interface DebugPanelProps {
  isOpen: boolean;
  setIsOpen: (open: boolean) => void;
}

export const DebugPanel: React.FC<DebugPanelProps> = ({ isOpen, setIsOpen }) => {
  const [debugData, setDebugData] = useState<{
    confluence: number;
    mlBuy: number;
    mlSell: number;
    mlNoTrade: number;
    lastGateFail: string | null;
    gateReasons: string[];
    signalCountByLevel: Record<string, number>;
    warnings: string[];
    last24hCount: number;
    buy24hCount: number;
    sell24hCount: number;
  }>({
    confluence: 0,
    mlBuy: 0,
    mlSell: 0,
    mlNoTrade: 0,
    lastGateFail: null,
    gateReasons: [],
    signalCountByLevel: { STRONG: 0, MEDIUM: 0, EARLY: 0 },
    warnings: [],
    last24hCount: 0,
    buy24hCount: 0,
    sell24hCount: 0,
  });

  const [testSignal, setTestSignal] = useState<DebugSignal | null>(null);

  // Fetch and analyze debug data from the API and /health
  useEffect(() => {
    async function fetchDebugData() {
      try {
        const [signals, healthRes]: [Signal[], Response | null] = await Promise.all([
          getSignals({ limit: 50 }),
          fetch('/health').catch(() => null),
        ]);
        const health = healthRes && healthRes.ok ? await healthRes.json().catch(() => null) : null;
        const nowSec = Math.floor(Date.now() / 1000);
        const recent24h = signals.filter((s) => s.time >= nowSec - 86400);
        const buy24hCount = recent24h.filter((s) => s.direction === 'BUY').length;
        const sell24hCount = recent24h.filter((s) => s.direction === 'SELL').length;
        const warnings: string[] = [];
        if (recent24h.length === 0) {
          warnings.push('No signals emitted in the last 24 hours of market data.');
        } else if (buy24hCount === 0 || sell24hCount === 0) {
          warnings.push(`One-sided flow in last 24h: ${buy24hCount} BUY / ${sell24hCount} SELL.`);
        }
        if (health) {
          if (health.engine !== 'running') {
            warnings.push(`Engine status is "${health.engine}" (expected "running").`);
          }
          const tickAge = typeof health.lastTickTime === 'number' && health.lastTickTime > 0
            ? nowSec - health.lastTickTime
            : 9999;
          if (tickAge > 1800) {
            warnings.push(`Engine heartbeat / tick age stale (${Math.round(tickAge / 60)}m > 2x M15 periods).`);
          }
        }

        if (signals.length > 0) {
          let totalConfluence = 0;
          let totalMlBuy = 0;
          let totalMlSell = 0;
          let totalMlNoTrade = 0;
          const levelCounts: Record<string, number> = { STRONG: 0, MEDIUM: 0, EARLY: 0 };

          for (const s of signals) {
            totalConfluence += s.confluence;
            totalMlBuy += s.ml.buy;
            totalMlSell += s.ml.sell;
            totalMlNoTrade += s.ml.noTrade;

            if (s.signalLevel === "STRONG") levelCounts.STRONG++;
            if (s.signalLevel === "MEDIUM") levelCounts.MEDIUM++;
            if (s.signalLevel === "EARLY") levelCounts.EARLY++;
          }

          const n = signals.length;
          setDebugData({
            confluence: totalConfluence / n,
            mlBuy: totalMlBuy / n,
            mlSell: totalMlSell / n,
            mlNoTrade: totalMlNoTrade / n,
            lastGateFail: recent24h.length ? `${recent24h.length} signals in last 24h` : "0 signals in last 24h — inspect funnel",
            gateReasons: warnings,
            signalCountByLevel: levelCounts,
            warnings,
            last24hCount: recent24h.length,
            buy24hCount,
            sell24hCount,
          });
        } else {
          setDebugData({
            confluence: 0,
            mlBuy: 0,
            mlSell: 0,
            mlNoTrade: 0,
            lastGateFail: "No signals found in database",
            gateReasons: warnings.length ? warnings : ["No signals in database yet"],
            signalCountByLevel: { STRONG: 0, MEDIUM: 0, EARLY: 0 },
            warnings,
            last24hCount: 0,
            buy24hCount: 0,
            sell24hCount: 0,
          });
        }
      } catch (err) {
        console.error("Debug panel fetch failed:", err);
        setDebugData({
          confluence: 0,
          mlBuy: 0,
          mlSell: 0,
          mlNoTrade: 0,
          lastGateFail: `Fetch error: ${(err as Error).message}`,
          gateReasons: ["Failed to fetch debug data"],
          signalCountByLevel: { STRONG: 0, MEDIUM: 0, EARLY: 0 },
          warnings: [`Fetch error: ${(err as Error).message}`],
          last24hCount: 0,
          buy24hCount: 0,
          sell24hCount: 0,
        });
      }
    }

    if (isOpen) fetchDebugData();
  }, [isOpen]);

  // Send test signal handler
  const handleTestSignal = async (direction: "BUY" | "SELL") => {
    try {
      // Create a test signal payload
      const testSignal: DebugSignal = {
        id: `test-${Date.now()}`,
        symbol: "XAUUSD",
        direction,
        timeframe: "H1",
        entry: 2000, // current approximate price
        sl: direction === "BUY" ? 1990 : 2010,
        tp1: direction === "BUY" ? 2010 : 1990,
        tp2: direction === "BUY" ? 2020 : 1980,
        tp3: direction === "BUY" ? 2030 : 1970,
        rr: 2.0,
        confidence: 80,
        confluence: 75,
        mlBuy: direction === "BUY" ? 80 : 0,
        mlSell: direction === "SELL" ? 80 : 0,
        mlNoTrade: 0,
        signalLevel: "STRONG",
        status: "OPEN",
        reasons: ["Test signal from debug panel"],
        whyNot: [],
      };

      setTestSignal(testSignal);
    } catch (err) {
      console.error("Test signal failed:", err);
    }
  };

  if (!isOpen) return null;

  return (
    <div
      className="fixed top-0 left-0 right-0 bottom-0 bg-black/60 backdrop-blur-sm z-50 flex items-center justify-center p-4"
    >
      <div
        className="bg-slate-900 rounded-2xl p-6 max-w-md w-full border border-slate-700 shadow-2xl"
      >
        <div className="flex items-center justify-between mb-6">
          <h2 className="text-xl font-bold text-gold">🔧 Analysis Debug Panel</h2>
          <button
            onClick={() => setIsOpen(false)}
            className="text-slate-400 hover:text-white transition-college"
          >
            ✕ Close
          </button>
        </div>

        {/* Warnings banner */}
        {debugData.warnings.length > 0 && (
          <div className="mb-4 rounded-lg border border-amber-500/50 bg-amber-500/10 p-3 text-xs text-amber-200">
            <div className="font-bold text-amber-300">Health &amp; Flow Warnings</div>
            <ul className="mt-1 list-disc space-y-0.5 pl-4">
              {debugData.warnings.map((w, idx) => (
                <li key={idx}>{w}</li>
              ))}
            </ul>
          </div>
        )}

        {/* Confluence & ML Scores Section */}
        <div className="mb-6 p-4 rounded-lg border border-slate-700 bg-slate-950">
          <h3 className="text-font text-sm font-medium text-slate-300 mb-4">Current Scores</h3>
          <div className="grid grid-cols-2 gap-3">
            <div>
              <p className="text-slate-400 text-xs mb-1">Confluence Score</p>
              <p className="text-2xl font-bold text-gold">{debugData.confluence.toFixed(1)}</p>
            </div>
            <div>
              <p className="text-slate-400 text-xs mb-1">ML Buy Confidence</p>
              <p className={`text-2xl font-bold ${debugData.mlBuy > 50 ? 'text-green-400' : 'text-red-400'}`}>
                {debugData.mlBuy}
              </p>
            </div>
            <div>
              <p className="text-slate-400 text-xs mb-1">ML Sell Confidence</p>
              <p className={`text-2xl font-bold ${debugData.mlSell > 50 ? 'text-green-400' : 'text-red-400'}`}>
                {debugData.mlSell}
              </p>
            </div>
            <div>
              <p className="text-slate-400 text-xs mb-1">ML No-Trade</p>
              <p className={`text-2xl font-bold ${debugData.mlNoTrade > 50 ? 'text-red-400' : 'text-slate-400'}`}>
                {debugData.mlNoTrade}
              </p>
            </div>
          </div>

          {/* Signal Level Distribution */}
          <p className="text-slate-400 text-xs mt-2">
            STRONG: {debugData.signalCountByLevel.STRONG} &
            MEDIUM: {debugData.signalCountByLevel.MEDIUM} &
            EARLY: {debugData.signalCountByLevel.EARLY}
          </p>
        </div>

        {/* Gate Status Section */}
        <div className="mb-6 p-4 rounded-lg border border-slate-700 bg-slate-950">
          <h3 className="text-font text-sm font-medium text-slate-300 mb-4">Current Gate Status</h3>
          <p className={`text-sm ${debugData.lastGateFail ? '' : 'text-green-400'}`}>
            {debugData.lastGateFail || 'All gates passing'}
          </p>
          <p className="text-xs mt-1 text-slate-400">
            {debugData.gateReasons.length > 0
              ? debugData.gateReasons.join(". ") + "."
              : "No gates currently blocking"}
          </p>
        </div>

        {/* Test Signal Section */}
        <div className="p-4 rounded-lg border border-slate-700 bg-slate-950 mb-6">
          <h3 className="text-font text-sm font-medium text-slate-300 mb-3">Send Test Signal</h3>
          <div className="grid grid-cols-2 gap-2 mb-3">
            <button
              onClick={() => handleTestSignal("BUY")}
              className="flex-1 rounded-md px-3 py-2 text-sm font-medium bg-green-600 text-white hover:bg-green-500 transition-colors"
            >
              TEST BUY
            </button>
            <button
              onClick={() => handleTestSignal("SELL")}
              className="flex-1 rounded-md px-3 py-2 text-sm font-medium bg-red-600 text-white hover:bg-red-500 transition-colors"
            >
              TEST SELL
            </button>
          </div>
          {testSignal !== null && (
            <p className="text-xs text-slate-400 mt-2">
              Will send {testSignal.direction} at entry {testSignal.entry} with
              RL: {testSignal.rr}:1, level: {testSignal.signalLevel}
            </p>
          )}
        </div>

        {/* Notification Controls */}
        <div className="p-4 rounded-lg border border-slate-700 bg-slate-950">
          <h3 className="text-font text-sm font-medium text-slate-300 mb-3">
            Notification Settings
          </h3>
          <p className="text-xs text-slate-400">
            Browser notifications:{" "}
            {'Notification' in window &&
              Notification.permission === "granted" &&
              "enabled"}
            {'Notification' in window &&
              Notification.permission !== "granted" &&
              "disabled (click to allow)"}
          </p>
          <button
            onClick={() => {
              if ('Notification' in window) {
                Notification.requestPermission().then((permission) => {
                  console.log("Notification permission:", permission);
                });
              }
            }}
            className="mt-2 text-sm underline text-slate-300 hover:text-white cursor-pointer"
          >
            {'Notification' in window ? 'Adjust permissions' : 'N/A'}
          </button>
        </div>

        {/* Signal Count Info */}
        <p className="text-center text-xs text-slate-500 mt-4">
          Signals filtered by:{" "}
          {"ALL directions / ALL timeframes / ALL statuses / ALL levels"}
        </p>
      </div>
    </div>
  );
};