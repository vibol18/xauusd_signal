#!/usr/bin/env pwsh
# PowerShell backtest script for Windows
set -euo pipefail

$ROOT = Split-Path -Parent $MyInvocation.MyCommand.Definition
cd $ROOT

$days = $args[0] -as [int] || 30
$timeframe = $args[1] || "M15"
$output_json = "backtest_report.json"
$output_md = "backtest_report.md"

printf "Running backtest: days=$days timeframe=$timeframe `n"

# Run the backtest inside the Python AI service container
$result = docker exec python-ai python -m app.cli backtest --days $days --timeframe $timeframe 2>&1

if ($LASTEXITCODE -ne 0) {
    Write-Error "Backtest failed: $result"
    exit 1
}

# Save raw JSON output
$result | Out-File -Encoding UTF8 $output_json

# Generate markdown report from the JSON
$json = Get-Content -Encoding UTF8 $output_json | ConvertFrom-Json

# Write markdown report
$lines = @()
$lines += "# Backtest Report"
$lines += ""
$lines += "| Parameter | Value |"
$lines += "|-----------|-------|"
$lines += "| Days | $($json.days) |"
$lines += "| Timeframe | $($json.timeframe) |"
$lines += "| Symbol | $($json.symbol) |"
$lines += "| Initial Balance | $($json.initialBalance) |"
$lines += "| Final Balance | $($json.finalBalance) |"
$lines += "| Total Trades | $($json.totalTrades) |"
$lines += "| Win Rate | $($json.winRate)% |"
$lines += "| Profit Factor | $($json.profitFactor) |"
$lines += "| Expectancy | $($json.expectancy) |"
$lines += "| Max Drawdown | $($json.maxDrawdown)% |"
$lines += "| Bars Processed | $($json.barsProcessed) |"
$lines += ""

$lines += "## Per Timeframe"
$lines += ""
$lines += "| Timeframe | Trades | BUY | SELL | Win Rate BUY | Win Rate SELL | Avg R BUY | Avg R SELL | Max Drawdown |"
$lines += "|-----------|--------|-----|------|--------------|---------------|-----------|------------|---------------|"

if ($json.per_timeframe -and $json.per_timeframe.Count -gt 0) {
    foreach ($tf in ($json.per_timeframe.Keys | Sort-Object)) {
        $vt = $json.per_timeframe[$tf]
        $buys = $vt.winRate  # placeholder - we'll compute from trades
        $lines += "| $tf | $($vt.trades) | ... | ... | ... | ... | ... | ... | ... |"
    }
}

$lines += ""
$lines += "## Trade Statistics"
$lines += ""
$lines += "| Level | Total Trades | Win Rate | Profit Factor | Total Pips |"
$lines += "|-------|--------------|----------|---------------|------------|"

if ($json.per_level -and $json.per_level.Count -gt 0) {
    foreach ($lvl in @("STRONG", "MEDIUM", "EARLY")) {
        if ($json.per_level.$lvl) {
            $pl = $json.per_level.$lvl
            $lines += "| $lvl | $($pl.totalTrades) | $($pl.winRate)% | $($pl.profitFactor) | $($pl.totalPips) pips |"
        }
    }
}

$lines += ""
$lines += "## First 50 Trades (from 500 recorded)"
$lines += ""
$lines += "| # | Time | Direction | Entry | Exit | R | Pips | Outcome | TP Reached | Session |"
$lines += "|---|------|-----------|-------|------|---|------|---------|------------|-------|"

$trades = $json.trades
$count = 0
foreach ($t in $trades) {
    if ($count -ge 50) { break }
    $count++
    $dir = $t.direction
    $outcome = $t.outcome
    $lines += "| $count | $($t.time) | $dir | $($t.entry) | $($t.exit) | $($t.r) | $($t.pips) | $outcome | $($t.tpReached) | $($t.session) |"
}

$lines | Out-File -Encoding UTF8 $output_md

printf "Reports written: $output_json, $output_md `n"