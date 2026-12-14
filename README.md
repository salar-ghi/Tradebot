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

## API

| Endpoint | Description |
|----------|-------------|
| `GET /health` | Health check |
| `GET /api/timeframes` | Supported intervals |
| `GET /api/search?q=sol` | Symbol suggestions |
| `GET /api/symbols` | Symbols already cached |
| `GET /api/history?symbol=solana&timeframe=1d` | Cache-first history |
| `GET /api/history?symbol=solana&timeframe=1d&force=true` | Force re-download |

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
