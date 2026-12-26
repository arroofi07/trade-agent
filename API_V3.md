# Futures Analysis API V3

V3 analyzes active Bitget USDT-settled linear perpetual contracts. V1 and its
Indodax data source remain unchanged; V2 and V3 use Bitget futures market data.
V3 is a separate baseline strategy, not a calibrated probability model or order
executor.

## Enable and migrate

For a new Dokploy database, `go run . db-migrate` (or `/app/api-trade db-migrate`
inside the image) explicitly prepares all application models, including v3.
See [DOKPLOY.md](DOKPLOY.md). For an existing deployment that only needs v3,
the targeted SQL migration below remains available.

1. Review and apply `migrations/004_analysis_snapshots_v3.sql` to the target
   PostgreSQL database using the deployment's normal migration process. This
   migration adds a separate table; it does not rewrite old history or outcomes.
2. Set `ANALYSIS_V3_ENABLED=true` and restart the API. Default is `false` (v3
   endpoints return 404). The v3 migration is deliberately not run by startup's
   legacy AutoMigrate routine.
3. Configure the existing AI variables (`AI_MODEL`, `OPENAI_API_KEY`,
   `OPENAI_MODEL`, `ANTHROPIC_API_KEY`, `CLAUDE_MODEL`, `ANTHROPIC_BASE_URL`) as
   needed. No exchange credentials are needed for these public market requests.
4. Move a client explicitly to v3 and compare results before switching its main
   workflow. Disable the flag to remove v3 routes again; retained snapshots and
   legacy endpoints are unaffected.

Do not interpret a v3 score as the v2 confidence field. V3 deliberately does not
expose `confidence`, `final_confidence`, leverage recommendations, or position
sizes. Legacy calibration and outcome labeling never consume v3 snapshots.

## Analyze one symbol

```http
GET /api/crypto/analyze-v3/BTCUSDT?timeframe=1h
```

Accepted timeframes: `15m`, `1h`, `4h`, `1d`; default `1h`. Other intervals return
400 rather than being silently mapped. `BTC`, `BTC-USDT`, and `BTCUSDT` normalize
to the same contract. Slash-separated symbols can be normalized by the provider;
clients should use `BTCUSDT` in the route to avoid URL path separator ambiguity.
IDR/USDC pairs, inactive contracts and dated futures are rejected. Bare assets are
resolved through instrument metadata, not through a substring heuristic.

The response includes:

| Field | Meaning |
| --- | --- |
| `analysis_id` | UUID used for snapshot and diagnostic correlation |
| `instrument` | Exchange, market type, canonical symbol, quote/settlement currency, tick size |
| `as_of` | Fixed UTC candle snapshot cutoff used for all four timeframes |
| `analyzed_at` | Time the analysis and AI validation finished |
| `ticker` | Latest Bitget quote, turnover in USDT, mark/index prices, funding, server timestamp |
| `ticker.missing`, `ticker.invalid` | Distinguish absent or invalid fields from actual zero values |
| `timeframes` | `15m`, `1h`, `4h`, `1d`, each with quality, indicators, patterns and quant direction |
| `direction_score` | Existing quant baseline's bullish direction score, 0–100 |
| `signal_strength` | `min(100, 2 * abs(direction_score - 50))`; heuristic, not win probability |
| `grade` | A+/A/B+/B/C/D based on strength thresholds 85/75/65/55/40 |
| `calibration_status` | Always `uncalibrated` for this version |
| `supporting_timeframes`, `opposing_timeframes` | Intraday votes relative to the candidate direction |
| `daily_bias` | BULLISH, BEARISH or NEUTRAL |
| `ai` | Validation status, provider, verdict and short explanation |
| `final_signal` | LONG, SHORT or WAIT |
| `reasons` | Machine-readable reasons such as `quant_neutral` or `ai_unavailable` |
| `trade_plan` | Final validated levels, or `null` whenever signal is WAIT |
| `persistence` | `saved`, `failed`, or `disabled` (test/embedded service without a store) |
| `strategy_version`, `prompt_version` | Versions needed to identify reproducible behavior |

The ticker is a current quote. `as_of` is the analysis cutoff. Each timeframe keeps the latest 100 candles, including the still-running bar, matching V2. `quality.last_close` is the last completed candle close, not the scheduled close of a running bar.
Funding zero is preserved as zero; missing/invalid funding is null with an explicit
quality marker. Optional funding/mark/index gaps do not silently become zero and
are visible to the validator. Missing/invalid execution quote or volume blocks a
trade candidate. Ticker server time must be within 30 seconds in the past or
5 seconds in the future relative to the application clock; keep the host clock
synchronized.

## Decision rules

1. Fetch up to 201 raw candles for each required timeframe and keep the latest
   100 bars, including the still-running candle, matching V2. Require at least 60
   consecutive candles so newer listings can be scored. Reject invalid OHLCV,
   gaps, conflicting duplicates and all-zero candle volume. Identical duplicates
   are collapsed.
2. Compute full-precision indicators. StochRSI uses RSI14, a 14-value stochastic
   window, SMA3 K and SMA3 D. Flat RSI/stochastic windows use neutral 50. Pattern
   scoring uses neutral 5 plus bullish minus bearish points and divergence
   adjustments. Inverted Hammer and Shooting Star require opposite preceding
   trend contexts and cannot both be emitted for one candle.
3. Keep the existing direction thresholds and component weights as a baseline:
   LONG requires total >65 and trend >=15; SHORT requires total <35 and trend <=8.
   Primary-timeframe scoring uses the live last price, matching V2. These are
   heuristic rules, not fitted performance claims.
4. Keep the primary-timeframe quant direction. Other timeframe votes are
   recorded, but WAIT or opposing votes, including daily bias, do not by
   themselves force WAIT. A missing or invalid primary timeframe produces WAIT.
   Incomplete secondary timeframes stay visible in the payload and do not block
   the primary setup.
5. Require 24h turnover >=250,000 USDT and primary ATR/last price in 0.1%–4.5%.
   Entry reference is ask for LONG and bid for SHORT. SL distance is 2 ATR. Round
   to instrument tick size, recompute risk, then construct 1.5R/2.5R/4R targets.
   Recheck positivity, ordering and each actual RR (minimum 1.3). A collapsed or
   invalid plan becomes WAIT.
6. Call AI only for candidates passing deterministic gates. AI can approve,
   reject, or report insufficient data. Reject and insufficient data yield WAIT;
   neither can reverse direction, override levels or change strength. A valid
   rejection does not trigger another provider in search of approval.
7. On malformed response, provider failure or per-attempt timeout, try the next
   configured provider. If none succeeds, retain the deterministic result with
   `ai.status=ai_unavailable` and the same reason code.
8. Persist the final result and plan as an immutable JSON snapshot. Persistence
   failure is logged with analysis ID and returned as `persistence=failed`;
   it does not fabricate a successful save or change the trading decision.

Risk/reward is **gross**: fee, slippage and funding payments are not included.
Trade levels are reference levels, not orders or guarantees of a fill. Portfolio
risk, contract quantity rounding, leverage selection and liquidation modeling
are outside this version. Existing funding is contextual input, not a P&L forecast.

## Scan

```http
GET /api/crypto/scan-opportunities-v3?timeframe=1h&universe=popular&universe_limit=40&top=10&min_strength=30&signal_mode=all&sort_by=strength
```

| Query | Default | Allowed |
| --- | --- | --- |
| `timeframe` | `1h` | 15m, 1h, 4h, 1d |
| `universe` | popular | popular, gainer, loser, new |
| `universe_limit` | 40 | 1–100 |
| `top` | 10 | 1–40 |
| `min_strength` | 30 | 0–100 |
| `signal_mode` | all | all, long, short |
| `sort_by` | strength | strength, volume |

The universe is filtered through eligible instrument metadata, then ranked by
the selected list: `popular` uses USDT turnover, `gainer` and `loser` use 24h
price change, and `new` uses Bitget `openTime`. Each symbol uses the same pipeline as individual analysis and is saved,
including completed WAIT outcomes. Up to four analyses run simultaneously across
all v3 requests. Upstream calls share a 100 ms pacing limiter.

The response has `options`, `as_of`, `completed_at`, `universe_size`, `scanned`,
`tradable_count`, `candidates`, `skipped`, `wait_summary`, `near_misses`,
`partial`, and `cache_hit`.
`tradable_count` counts all candidates passing requested filters before `top` is
applied. `skipped` contains symbol/reason for failures or unfinished work;
completed WAIT results are not trade candidates. `wait_summary` counts the last
WAIT reason for scanned symbols that did not become candidates. `near_misses`
lists up to 10 symbols whose primary timeframe was LONG or SHORT but the final
signal was WAIT. A scan with incomplete work
returns HTTP 200 with `partial=true` and is not cached.

Results are cached for at most 20 seconds and never beyond the next 15-minute
candle boundary or the 30-second quote freshness window. Keys include timeframe, universe list, universe limit, top, minimum strength,
signal mode, sorting, and strategy version. Cache hits retain original timestamps
and analysis IDs; they do not generate duplicate snapshots.

## Errors, deadlines and diagnostics

- HTTP 400: invalid parameters or unsupported contract/timeframe.
- HTTP 502: unavailable/malformed primary market source.
- HTTP 504: analysis deadline or propagated cancellation.
- HTTP 200 + WAIT: usable response with failed data, direction or risk checks.
- HTTP 200 + `persistence=failed`: analysis available but snapshot not saved.
- Default deadline: individual analysis 70 seconds, scan 300 seconds, each AI
  attempt 25 seconds, snapshot write 3 seconds (all bounded by their parent).
- HTTP transport timeout is 12 seconds. Retry transient transport/5xx/rate-limit
  failures up to three attempts within the request deadline. All provider waits
  honor cancellation. Instruments are cached for 10 minutes with pagination and
  a shared in-flight refresh; expired metadata is not silently reused on error.

Monitor `v3_validator_failed` and `v3_snapshot_failed` structured logs, partial
scan counts, rejected-data reasons and latency. Do not use v3 scores as calibrated
confidence until outcome evaluation and chronological validation are implemented.

## Bitget execution

An optional executor is available through
`POST /api/crypto/scan-opportunities-v3/execute` and
`POST /api/crypto/analyze-v3/:symbol/execute`. Read-only `GET` analysis and
scan routes never place orders. Both execution routes require `Authorization: Bearer
<BITGET_AUTOMATION_TOKEN>`. Execution only considers candidates with
`signal_strength` greater than 56 (`min_strength` default 57 on execute). Enable only one mode. Demo uses
`BITGET_TESTNET_AUTO_TRADE=true` plus demo API credentials and sends the Bitget
demo-trading header. Live uses `BITGET_LIVE_AUTO_TRADE=true` plus
`BITGET_API_KEY`, `BITGET_API_SECRET`, and `BITGET_PASSPHRASE`, and trades with
real funds. Both modes require `ANALYSIS_V3_ENABLED=true` and a random
automation token of at least 32 characters. Apply
`migrations/005_bitget_executions.sql` or run `go run . db-migrate` before
enabling execution. Live mode must not reuse demo API keys.

Analysis and execution both use Bitget USDT perpetual market data. The executor
uses public Bitget prices for a final price-drift check. Execution requires
`signal_strength > 56`, a LONG or SHORT direction, and a trade plan. AI
`insufficient_data` or `ai_unavailable` does not block execution; an explicit
AI `reject` still does. If analysis ended WAIT only because of a soft AI
outcome, execution rebuilds the trade plan from the primary timeframe. It
rejects price drift above 0.5%, stale execution quotes, scans that completed
no symbols, repeated positions, ATR outside the plan range, stop-loss data,
and insufficient balance/risk limits. If risk sizing lands below the exchange
minimum notional, size is raised to that minimum when remaining daily loss
capacity and available margin still allow it. A scan that finished some symbols still
executes the completed eligible candidates. Orders request isolated margin,
cap leverage at 15x, and attach a full-position stop-loss. After submit, the
executor retries the position read for a few seconds and verifies fill side
and size. It then places staged take-profit plans for `targets[0]`,
`targets[1]`, and `targets[2]`, splitting size as evenly as the contract step
allows and leaving any remainder on the later targets. If the fill matches but
protection is not yet visible, it attaches SL and the staged TPs instead of
closing. It closes the position only when the fill side or size does not match
the plan, or when SL or staged TPs still cannot be attached. A temporary
position-read failure leaves the submitted order marked unknown and does not
flash-close a valid fill. It
reserves an estimated 0.2% round-trip fee
in order sizing; actual fees and slippage can differ. Risk defaults are 10% of
USDT equity per position and a 25 USDT daily loss ceiling; open risk to
existing stop-losses counts against that ceiling. Missing PnL, position mode,
position, contract, or journal data fails closed. An execution record is
reserved before submission so uncertain submissions are not retried by scans.

API keys and the bearer token must be supplied through secret environment
variables, never source control or request URLs. Live execution uses real
funds; start with small risk and verify fills plus SL/TP on the exchange.

## Verification

```sh
go test ./... -timeout 30s
go vet ./...
```

Tests use analytic indicator fixtures, simulated market HTTP transports, fake AI
providers and GORM SQL dry-run. They do not call live exchanges, paid AI APIs or a
production database. Tests cover legacy route availability, v3 feature flag,
validation, indicator precision, both trade directions, MTF, AI fallback/rejection,
scan parity/cache/partial results and snapshot failure handling.

Integration references: Bitget [contract configuration](https://www.bitget.com/api-doc/contract/market/Get-All-Symbols-Contracts),
[tickers](https://www.bitget.com/api-doc/contract/market/Get-Ticker),
[candles](https://www.bitget.com/api-doc/contract/market/Get-Candle-Data), and
[OpenAI structured outputs and JSON-mode validation](https://developers.openai.com/api/docs/guides/structured-outputs?api-mode=chat).
