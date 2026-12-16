# Tradebot

Local market-history terminal: download crypto/FX-linked candle history once, store it in SQL Server, then chart from cache on every later request.

## Stack

- **Backend:** Go (Chi) + SQL Server
- **Frontend:** Next.js 15 + Tailwind + shadcn/ui + TradingView Lightweight Charts
- **Market data:** Binance public klines via `data-api.binance.vision`

## Prerequisites

- Go 1.22+
- Node.js 20+
- SQL Server running on `localhost` with SQL auth (`sa` / `1234512345`)
- Database `TradebotDB` (created automatically if missing via SQL scripts / first connect expects DB to exist)

## Quick start

### 1. Backend

```powershell
cd backend
go run ./cmd/server
```

API: `http://localhost:8080`

### 2. Frontend

```powershell
cd frontend
npm install
npm run dev
```

UI: `http://localhost:3000`

## Product behavior

1. User searches a symbol (e.g. `solana`).
2. Backend resolves it to an exchange pair (`SOLUSDT`).
3. If candles for that symbol + timeframe already exist in SQL Server → return **cache**.
4. Otherwise download history from Binance, persist candles + metadata, return **download**.
5. Frontend renders candlesticks; switching timeframe repeats the same cache-first flow.

## API & Swagger UI

Interactive Swagger / OpenAPI documentation is available in your browser when the backend is running:

- **Swagger UI:** `http://localhost:8080/swagger/index.html`

Regenerate OpenAPI specs after handler changes with:

```powershell
cd backend
swag init -g cmd/server/main.go
```

| Endpoint | Description |
|----------|-------------|
| `GET /swagger/index.html` | Interactive OpenAPI / Swagger UI |
| `GET /health` | Health check |
| `GET /api/timeframes` | Supported intervals |
| `GET /api/search?q=sol` | Symbol suggestions |
| `GET /api/symbols` | Symbols already cached |
| `GET /api/history?symbol=solana&timeframe=1d` | Cache-first history (`&force=true` to refresh) |
| `GET /api/metrics?symbol=SOLUSDT` | CoinGecko Market Cap / ATH / ATL (15m cache) & Dataset High/Low |
| `GET /api/price-action?symbol=SOLUSDT&timeframe=1h` | Filtered Price Action analysis (`onlyActive=true&maxZones=3`) |
| `GET /api/stream?symbol=SOLUSDT&timeframe=1m` | Live SSE candlestick & prediction feed |
| `POST /api/backtest` | Run walk-forward strategy backtest |
| `GET /api/backtest/runs` | List saved backtest runs & strategy stats |
| `GET /api/bot/status` | Paper trading engine status |
| `POST /api/bot/start` | Start Paper trading bot |
| `POST /api/bot/stop` | Stop Paper trading bot |
| `POST /api/bot/kill-switch` | Emergency halt + close open paper positions |
| `GET /api/bot/predictions` | List prediction journal |
| `GET /api/bot/strategy-stats` | Strategy experience metrics |
| `GET /api/bot/stream` | Live SSE bot prediction updates |

## Config

Backend reads env vars (defaults match local SQL Server):

- `PORT=8080`
- `DB_HOST=localhost`
- `DB_PORT=1433`
- `DB_USER=sa`
- `DB_PASSWORD=1234512345`
- `DB_NAME=TradebotDB`
- `DB_ENCRYPT=disable`

Frontend: `NEXT_PUBLIC_API_URL=http://localhost:8080`

## Notes for PM / PO

- First load of a new timeframe can take a few seconds (multi-page Binance fetch).
- Cached loads should feel instant.
- Force refresh is available when you deliberately want fresh data.
- Forex coverage is limited to pairs that exist on Binance (e.g. EURUSDT-style markets), not full traditional FX desks.
