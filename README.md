# forecast-mcp

[![ci](https://github.com/Yafet01/forecast-mcp/actions/workflows/ci.yml/badge.svg)](https://github.com/Yafet01/forecast-mcp/actions/workflows/ci.yml)

An [MCP](https://modelcontextprotocol.io) server that lets an AI assistant ask a medicine demand forecasting app what to order. Ask Claude "we have 20 packets of amoxicillin and delivery takes three weeks, what should we order?" and it calls the forecast instead of guessing.

It talks to the [medicine demand forecasting app](https://medicine-demand-forecast.onrender.com) ([code](https://github.com/Yafet01/medicine-demand-forecast), [case study](https://yafet01.github.io/portfolio/forecasting.html)). It only reads that app's public, aggregated figures. No patient records and no sign-in.

## Tools

| Tool | What it does |
|---|---|
| `list_medicines` | The medicines the app has records for, with packet and record counts |
| `forecast_demand` | Monthly demand in packets for one medicine, the safety margin, and its last six months of real history |
| `suggest_order` | How many packets to order now, from stock on the shelf, delivery weeks and months to cover. Also says when stock runs out |
| `forecast_accuracy` | Which method the app uses and how far off it has been on past months |

Medicine names ignore case. A wrong name gets an error that lists the real ones, so the assistant can correct itself.

## Run it

You need Go 1.25 or newer.

```powershell
go build -o forecast-mcp.exe .
```

Add it to Claude Code:

```powershell
claude mcp add forecast -- C:\path\to\forecast-mcp.exe
```

Or to Claude Desktop, in `claude_desktop_config.json`:

```json
{ "mcpServers": { "forecast": { "command": "C:\\path\\to\\forecast-mcp.exe" } } }
```

To use your own copy of the app, set `FORECAST_API_URL` (default: the live demo).

The live demo runs on a free host that sleeps when idle, so the first question after a quiet spell can take up to a minute.

## Example

A real call, with 20 packets in stock and a three-week delivery:

```json
{
  "medicine": "Amoxicillin",
  "order_packets": 41,
  "expected_demand_packets": 32.7,
  "safety_margin_packets": 27.4,
  "months_until_empty": 1.22,
  "summary": "Order 41 packets of Amoxicillin: expect 32.7 packets of demand plus a 27.4 packet safety margin, less 20 in stock. Stock runs out in about 1.2 months."
}
```

The app's sample data is invented, so read the numbers as a demonstration of the tool, not as advice for a real pharmacy.

## How it works

- Built on the [official Go SDK](https://github.com/modelcontextprotocol/go-sdk), over stdio. Logs go to stderr because stdout carries the protocol.
- `suggest_order` reuses the app's own order rule, ported from its `order.ts`. I checked both give the same answer (41 packets, 1.2222 months) on a live forecast. If you change one, change the other.
- Safety margins come from the app: they cover the shortfall in 9 of 10 backtests. When a medicine has too little history, the tool says so and orders the expected demand only.

## Tests

```powershell
go test ./...
```

The tests run the server against a fake copy of the app through a real MCP client, so they never touch the live site. They cover the order rule (empty shelf, plenty of stock, run-out date, no safety margin), name matching, unknown medicines and bad input.

## Limits

- Read-only. It cannot load a file or change records.
- One forecast request per question, with no caching. Fine for a person chatting, not for heavy automation against a free host.
