import { useStore } from '@/store/useStore';

/**
 * Concept performance page: shows win-rate / pip contribution per analysis
 * concept (order block, FVG, liquidity sweep, …) from the aggregate stats.
 */
export function ConceptsDrawer() {
  const stats = useStore((state) => state.stats);
  const rows = stats?.conceptStats ?? [];

  return (
    <section className="panel overflow-hidden">
      <header className="flex items-center justify-between border-b border-line px-4 py-3">
        <div>
          <h2 className="text-sm font-semibold text-fg">Concept performance</h2>
          <p className="mt-0.5 text-xs text-muted">Win rate and pip contribution per confluence concept.</p>
        </div>
        <span className="font-mono text-[10px] text-muted">{rows.length} concepts</span>
      </header>

      {rows.length === 0 ? (
        <div className="px-4 py-10 text-center text-sm text-muted">
          No concept statistics yet — they appear once closed signals have outcomes.
        </div>
      ) : (
        <div className="overflow-x-auto">
          <table className="w-full text-left text-xs">
            <thead className="text-[10px] uppercase tracking-widest text-muted">
              <tr className="border-b border-line">
                <th className="px-4 py-2 font-medium">Concept</th>
                <th className="px-3 py-2 text-right font-medium">Signals</th>
                <th className="px-3 py-2 text-right font-medium">Win rate</th>
                <th className="px-3 py-2 text-right font-medium">Avg pips</th>
              </tr>
            </thead>
            <tbody>
              {rows.map((row) => (
                <tr key={row.concept} className="border-b border-line/60 last:border-0">
                  <td className="px-4 py-2 font-medium text-fg">{row.concept}</td>
                  <td className="px-3 py-2 text-right font-mono text-muted">{row.total}</td>
                  <td className={`px-3 py-2 text-right font-mono ${row.winRate >= 50 ? 'text-bull' : 'text-bear'}`}>
                    {row.winRate.toFixed(1)}%
                  </td>
                  <td className={`px-3 py-2 text-right font-mono ${row.avgPips >= 0 ? 'text-bull' : 'text-bear'}`}>
                    {row.avgPips.toFixed(1)}
                  </td>
                </tr>
              ))}
            </tbody>
          </table>
        </div>
      )}
    </section>
  );
}
