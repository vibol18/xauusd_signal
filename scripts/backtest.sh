#!/usr/bin/env bash
# Bash backtest script for Linux/macOS
set -euo pipefail

ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
cd "$ROOT"

days=${1:-30}
timeframe=${2:-M15}
output_json="backtest_report.json"
output_md="backtest_report.md"

printf "Running backtest: days=$days timeframe=$timeframe\n"

# Run the backtest inside the Python AI service container
result=$(docker exec python-ai python -m app.cli backtest --days "$days" --timeframe "$timeframe" 2>&1)

if [ $? -ne 0 ]; then
    echo "Backtest failed: $result"
    exit 1
fi

# Save raw JSON output
echo "$result" > "$output_json"

# Generate markdown report from the JSON
# (simple extraction - full report generation would use jq or python)
cat > "$output_md" <<MDEOF
# Backtest Report

| Parameter | Value |
|-----------|-------|
| Days | $days |
| Timeframe | $timeframe |
| Symbol | XAUUSD |
| Initial Balance | (from report) |
| Final Balance | (from report) |
| Total Trades | (from report) |
| Win Rate | (from report) |
| Profit Factor | (from report) |
| Expectancy | (from report) |
| Max Drawdown | (from report) |
| Bars Processed | (from report) |

MDEOF

echo "Reports written: $output_json, $output_md"