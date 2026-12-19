# dnstat

A fast, single-binary DNS benchmark tool that compares multiple DNS servers across **UDP**, **TCP**, **DoH** (DNS over HTTPS), **DoH over HTTP/3**, **DoT** (DNS over TLS) and **DoQ** (DNS over QUIC). It measures latency, jitter, handshake time and answer-size statistics so you can see which resolver is fastest and most reliable for your network.

## Features

- **Six protocols** in one run:
  - `udp` — plain UDP DNS (port 53)
  - `tcp` — TCP DNS with length-prefixed framing (port 53)
  - `doh` — DNS over HTTPS (`application/dns-message` over POST)
  - `h3` — DNS over HTTPS/3 (`application/dns-message` over POST, HTTP/3)
  - `dot` — DNS over TLS (port 853, length-prefixed framing)
  - `doq` — DNS over QUIC (port 853, length-prefixed framing, TLS 1.3 + ALPN `doq`)
- **Detailed statistics** per server/protocol/domain/record-type:
  - Latency: min, max, mean, median, p50, p75, p90, p95, p99, p99.9, stddev
  - Jitter: mean |Δrtt| and jitter p95
  - Handshake time (TCP/TLS/QUIC) and handshake p95
  - Response size (avg / min / max)
  - Answer-section hit count
  - Queries per second (QPS) and elapsed time
- **Error classification**: `timeout`, `io_timeout`, `canceled`, `refused`, `dns_fail`, `unreachable`, `reset`, `eof`, `conn_closed`, `tls_handshake`, `tls_cert`, `other`, with the raw error message shown alongside the classified category.
- **Concurrency** inside each benchmark run (`-concurrency`).
- **JSON output** (`-json`) and **CSV output** (`-csv`) for machine-readable results, plus a human-readable table and an optional compact latency summary (`-summary`).
- **File output** (`-out`) — write JSON or CSV results to a file (only with `-json` or `-csv`).

## Installation

Requires Go 1.22+.

```sh
git clone https://github.com/lenzeff/dnstat.git
cd dnstat
go build -o dnstat .
```

Or run directly:

```sh
go run . -servers 'udp://1.1.1.1,tcp://8.8.8.8'
```

## Usage

```sh
# Basic — compare two servers using UDP and TCP
./dnstat -servers 'udp://1.1.1.1,tcp://8.8.8.8'

# UDP, DoT, DoH, HTTP/3 and DoQ against AdGuard
./dnstat -servers 'udp://1.1.1.1,tls://9.9.9.9,https://cloudflare-dns.com/dns-query,h3://cloudflare-dns.com/dns-query,quic://dns.adguard-dns.com'

# DoH — pass a full URL
./dnstat -servers 'https://cloudflare-dns.com/dns-query'

# Custom record types, more queries, JSON output
./dnstat -servers 'udp://1.1.1.1,tls://9.9.9.9' -types A,AAAA -queries 100 -json

# Write CSV results to a file
./dnstat -servers 'udp://1.1.1.1,tls://9.9.9.9' -csv -out results.csv

# Show a compact latency summary with up to 5 rows (max: number of servers)
./dnstat -servers 'udp://1.1.1.1,tcp://8.8.8.8' -summary 5

# Full help with all flags and accepted values
./dnstat -help
```

### Server specification

Servers are given as URI schemes, comma-separated:

```
udp://host[:port]      — UDP DNS
tcp://host[:port]      — TCP DNS
tls://host[:port]      — DoT (DNS over TLS)
https://host[:port]/path — DoH (DNS over HTTPS)
h3://host[:port]/path  — DoH over HTTP/3
quic://host[:port]     — DoQ (DNS over QUIC)
```

- If the port is omitted, the default for the protocol is used:
  - `udp://` / `tcp://` → `53`
  - `tls://` → `853`
  - `quic://` → `853`
  - `https://` / `h3://` → `443`
- For `doh` and `h3`, the address must be a full URL with a path (e.g. `https://cloudflare-dns.com/dns-query`).

### Flags

| Flag | Default | Description |
|------|---------|-------------|
| `-servers` | *(required)* | Comma-separated server URIs |
| `-domains` | `example.com` | Comma-separated domains to resolve |
| `-types` | `A` | Record types: `A,AAAA,MX,CNAME,TXT,NS,SOA,PTR,SRV` |
| `-queries` | `50` | Queries per (server, domain, type) combination; must be greater than 0 |
| `-warmup` | `5` | Warmup queries (excluded from stats); must not be negative |
| `-timeout` | `5s` | Per-query timeout |
| `-handshake-timeout` | `5s` | Handshake timeout (TCP/TLS/QUIC) |
| `-concurrency` | `1` | Parallel queries inside a run; must be greater than 0 |
| `-summary` | `0` | Print a compact latency summary with N rows; `0` disables it, N cannot exceed the number of servers |
| `-json` | `false` | Emit JSON instead of the table |
| `-csv` | `false` | Emit CSV instead of the table |
| `-out` | `""` | Write results to a file (only with `-json` or `-csv`) |
| `-quiet` | `false` | Suppress EDNS support and error details |
| `-help` | `false` | Show full help with all flags and accepted values |

## Output

### Table

```
SERVER    PROTO  DOMAIN       TYPE  OK%   QPS   MIN   AVG   MED   P50   P90   P95   P99   MAX   SD    JITTER  HS    SIZE  ANS  EDNS
------    -----  ------       ----  ----  ----  ----  ----  ----  ----  ----  ----  ----  --    ------  ----  ----  ---  ----
cloudflare udp   example.com  A     100.0  12.3  4.10  5.40  5.02  5.02  8.90  9.10  10.40  12.30  1.80  2.10    0.00  61    50   100.0
```

Columns:

- `OK%` — share of successful queries
- `QPS` — queries per second
- `MIN/AVG/MED/P50/P90/P95/P99/MAX` — latency statistics, ms
- `JITTER` — mean |Δrtt|, ms
- `SD` — standard deviation, ms
- `HS` — handshake time (TCP/TLS/QUIC), ms
- `SIZE` — average response size, bytes
- `ANS` — number of answers with a non-empty answer section
- `EDNS` — share of successful responses carrying an EDNS0 OPT record

Errors are printed below the table with their classification and the raw error message.

### Summary

`-summary N` adds a compact p95 ranking below the table. Rows are sorted best first by p95; N is the maximum number of rows and cannot exceed the number of configured servers. The summary is printed only in table mode and is disabled by default.

```
SERVER          PROTO  DOMAIN       OK%     MED     P95     P99     JITTER  EDNS
──────────────────────────────────────────────────────────────────────────────────
9.9.9.9         DoT    google.com   100%    5.2ms   15.1ms  22.8ms  3.2ms   100%
quad9.net       DoQ    google.com   100%    4.9ms   14.5ms  21.3ms  2.9ms   100%
```

Columns: `SERVER`, `PROTO`, `DOMAIN`, `OK%`, `MED` (median), `P95`, `P99`, `JITTER`, `EDNS` (share of successful responses carrying an EDNS0 OPT record).

### JSON

`-json` emits a JSON array of results, one object per (server, protocol, domain, type):

```json
[
  {
    "server": "cloudflare",
    "proto": "udp",
    "domain": "example.com",
    "qtype": "A",
    "handshake_ms": 0.0,
    "stats": {
      "server": "cloudflare",
      "proto": "udp",
      "domain": "example.com",
      "qtype": "A",
      "total": 50,
      "ok": 50,
      "errors": 0,
      "err_types": {},
      "success_pct": 100,
      "min_ms": 4.10,
      "max_ms": 12.30,
      "mean_ms": 5.40,
      "median_ms": 5.02,
      "p50_ms": 5.02,
      "p75_ms": 7.80,
      "p90_ms": 8.90,
      "p95_ms": 9.10,
      "p99_ms": 10.40,
      "p999_ms": 11.80,
      "stddev_ms": 1.80,
      "jitter_ms": 2.10,
      "jitter_p95_ms": 3.40,
      "edns_supported": 50,
      "edns_pct": 100,
      "handshake_ms": 0.0,
      "handshake_p95_ms": 0.0,
      "avg_size_bytes": 61,
      "min_size_bytes": 61,
      "max_size_bytes": 61,
      "qps": 12.3,
      "elapsed_ms": 4.10,
      "rcodes": { "NOERROR": 50 },
      "answered": 50
    }
  }
]
```

### CSV

`-csv` emits a CSV table with one row per (server, protocol, domain, type), with the same statistics as the table:

```csv
server,proto,domain,qtype,total,ok,errors,success_pct,min_ms,max_ms,mean_ms,median_ms,p50_ms,p75_ms,p90_ms,p95_ms,p99_ms,p999_ms,stddev_ms,jitter_ms,jitter_p95_ms,handshake_ms,handshake_p95_ms,avg_size_bytes,min_size_bytes,max_size_bytes,qps,elapsed_ms,answered,edns_supported,edns_pct,err_types,raw_err
1.1.1.1,udp,example.com,A,50,50,0,100.00,4.10,12.30,5.40,5.02,5.02,7.80,8.90,9.10,10.40,11.80,1.80,2.10,3.40,0.00,0.00,61.0,61,61,12.3,4.10,50,50,100.00,,
```

### File output

`-out <file>` writes the results to a file instead of stdout. It is only available together with `-json` or `-csv`:

```sh
./dnstat -servers 'udp://1.1.1.1' -json -out results.json
./dnstat -servers 'udp://1.1.1.1' -csv -out results.csv
```

## Protocol notes

- **UDP** — single-shot `dns.Client.Exchange`; no handshake.
- **TCP** — persistent connection, 2-byte length-prefixed framing.
- **DoH** — `POST` with `application/dns-message`; connection reuse via `http.Transport`.
- **DoH over HTTP/3** — `POST` with `application/dns-message`; connection reuse via `http3.Transport`.
- **DoT** — TLS 1.2+ over TCP with length-prefixed framing.
- **DoQ** — QUIC (TLS 1.3, ALPN `doq`) with length-prefixed framing, DNS ID zero, and a client FIN after each query; one stream per query.

Handshake time is measured separately from query RTT. For UDP there is no handshake, so `HS` is `0.00`.

## Project layout

```
main.go        entry point, flags, orchestration
config.go       Config, ServerTarget, parsers, default ports
types.go        protocol constants, QueryResult, Stats
stats.go        computeStats, percentiles, error classification
resolver.go     Resolver interface + UDP/TCP/DoH/H3/DoT/DoQ implementations
benchmark.go    BenchResult, runOne, runBenchmark
report.go       printReport, printSummary, printJSON, printCSV
```