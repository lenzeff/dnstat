package main

import (
	"flag"
	"fmt"
	"os"
	"strings"
	"time"
)

// ============================================================================
// main
// ============================================================================

func main() {
	cfg := &Config{}

	flag.StringVar(&cfg.ServersRaw, "servers", "", "comma-separated server URIs: udp://host[:port], tcp://host[:port], tls://host[:port], https://host/path, h3://host/path, quic://host[:port]")
	flag.StringVar(&cfg.DomainsRaw, "domains", "example.com", "comma-separated domains")
	flag.StringVar(&cfg.TypesRaw, "types", "A", "record types: A, AAAA, MX, CNAME, TXT, NS, SOA, PTR, SRV")
	flag.IntVar(&cfg.Queries, "queries", 50, "queries per combination (must be greater than 0)")
	flag.IntVar(&cfg.Warmup, "warmup", 5, "warmup queries excluded from stats (must not be negative)")
	flag.DurationVar(&cfg.Timeout, "timeout", 5*time.Second, "per-query timeout (must be greater than 0)")
	flag.DurationVar(&cfg.HandshakeTO, "handshake-timeout", 5*time.Second, "handshake timeout (must be greater than 0)")
	flag.IntVar(&cfg.Concurrency, "concurrency", 1, "parallel queries inside a run (must be greater than 0)")
	flag.IntVar(&cfg.Summary, "summary", 0, "print a compact latency summary with N rows (0 disables; N cannot exceed the number of servers)")
	flag.BoolVar(&cfg.JSON, "json", false, "JSON output")
	flag.BoolVar(&cfg.CSV, "csv", false, "CSV output")
	flag.StringVar(&cfg.Out, "out", "", "write results to a file (only with -json or -csv)")
	flag.BoolVar(&cfg.Quiet, "quiet", false, "suppress EDNS support and error details")
	flag.BoolVar(&cfg.Help, "help", false, "show this help and exit")

	flag.Usage = printUsage
	flag.Parse()

	if cfg.Help {
		printUsage()
		return
	}

	if cfg.ServersRaw == "" {
		fmt.Fprintln(os.Stderr, "Error: specify servers via -servers")
		fmt.Fprintln(os.Stderr, "Example: -servers 'udp://1.1.1.1,tcp://8.8.8.8,tls://9.9.9.9,https://cloudflare-dns.com/dns-query,quic://dns.adguard-dns.com'")
		flag.PrintDefaults()
		os.Exit(1)
	}

	if cfg.JSON && cfg.CSV {
		fmt.Fprintln(os.Stderr, "Error: -json and -csv are mutually exclusive")
		os.Exit(1)
	}
	if cfg.Out != "" && !cfg.JSON && !cfg.CSV {
		fmt.Fprintln(os.Stderr, "Error: -out requires -json or -csv")
		os.Exit(1)
	}
	if cfg.Queries <= 0 {
		fmt.Fprintln(os.Stderr, "Error: -queries must be greater than 0")
		os.Exit(1)
	}
	if cfg.Warmup < 0 {
		fmt.Fprintln(os.Stderr, "Error: -warmup must not be negative")
		os.Exit(1)
	}
	if cfg.Concurrency <= 0 {
		fmt.Fprintln(os.Stderr, "Error: -concurrency must be greater than 0")
		os.Exit(1)
	}
	if cfg.Summary < 0 {
		fmt.Fprintln(os.Stderr, "Error: -summary must not be negative")
		os.Exit(1)
	}
	if cfg.Timeout <= 0 || cfg.HandshakeTO <= 0 {
		fmt.Fprintln(os.Stderr, "Error: -timeout and -handshake-timeout must be greater than 0")
		os.Exit(1)
	}

	var invalidServers []error
	cfg.Servers, invalidServers = parseServersWithErrors(strings.Split(cfg.ServersRaw, ","))
	for _, err := range invalidServers {
		fmt.Fprintln(os.Stderr, "Warning:", err)
	}
	cfg.Domains = splitNonEmpty(cfg.DomainsRaw)
	if len(cfg.Domains) == 0 {
		fmt.Fprintln(os.Stderr, "Error: specify at least one domain via -domains")
		os.Exit(1)
	}
	cfg.QTypes = parseQueryTypes(cfg.TypesRaw)

	if len(cfg.Servers) == 0 {
		fmt.Fprintln(os.Stderr, "Error: no valid servers parsed from -servers")
		os.Exit(1)
	}

	if !cfg.JSON && !cfg.CSV {
		fmt.Printf("dnstat: servers=%d, domains=%v, queries=%d, timeout=%v\n\n",
			len(cfg.Servers), cfg.Domains, cfg.Queries, cfg.Timeout)
	}

	results := runBenchmark(cfg)

	if cfg.Out != "" {
		f, err := os.Create(cfg.Out)
		if err != nil {
			fmt.Fprintln(os.Stderr, "Error:", err)
			os.Exit(1)
		}
		defer f.Close()
		if cfg.JSON {
			if err := printJSON(results, f); err != nil {
				fmt.Fprintln(os.Stderr, "Error writing output:", err)
				os.Exit(1)
			}
		} else {
			if err := printCSV(results, f); err != nil {
				fmt.Fprintln(os.Stderr, "Error writing output:", err)
				os.Exit(1)
			}
		}
		fmt.Printf("Results written to %s\n", cfg.Out)
		return
	}

	if cfg.JSON {
		if err := printJSON(results, os.Stdout); err != nil {
			fmt.Fprintln(os.Stderr, "Error writing output:", err)
			os.Exit(1)
		}
	} else if cfg.CSV {
		if err := printCSV(results, os.Stdout); err != nil {
			fmt.Fprintln(os.Stderr, "Error writing output:", err)
			os.Exit(1)
		}
	} else {
		printReport(results, cfg.Quiet)
		if cfg.Summary > 0 {
			printSummary(results, cfg.Summary, len(cfg.Servers))
		}
	}
}

func printUsage() {
	// flag.PrintDefaults writes to the flag set's output; send it to stdout
	// while printing help, then restore stderr for parse errors.
	flag.CommandLine.SetOutput(os.Stdout)
	defer flag.CommandLine.SetOutput(os.Stderr)

	fmt.Print(`dnstat — DNS benchmark tool (UDP, TCP, DoH, DoH over HTTP/3, DoT, DoQ)

Usage:
  dnstat -servers '<uri>[,<uri>...]' [flags]

Server URIs (comma-separated):
  udp://host[:port]         UDP DNS            (default port 53)
  tcp://host[:port]         TCP DNS            (default port 53)
  tls://host[:port]         DoT                (default port 853)
  https://host[:port]/path  DoH                (default port 443)
  h3://host[:port]/path     DoH over HTTP/3    (default port 443)
  quic://host[:port]        DoQ                (default port 853)

Record types (-types):
  A, AAAA, MX, CNAME, TXT, NS, SOA, PTR, SRV

Flags:
`)
	flag.PrintDefaults()
	fmt.Print(`
Examples:
  dnstat -servers 'udp://1.1.1.1,tcp://8.8.8.8'
  dnstat -servers 'https://cloudflare-dns.com/dns-query,h3://cloudflare-dns.com/dns-query'
  dnstat -servers 'quic://dns.adguard-dns.com' -queries 100 -summary 5
  dnstat -servers 'udp://1.1.1.1' -json -out results.json
`)
}

func splitNonEmpty(raw string) []string {
	var values []string
	for _, value := range strings.Split(raw, ",") {
		if value = strings.TrimSpace(value); value != "" {
			values = append(values, value)
		}
	}
	return values
}
