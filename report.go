package main

import (
	"encoding/csv"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"sort"
	"strconv"
	"strings"
	"text/tabwriter"
)

// ============================================================================
// Report
// ============================================================================

func printReport(results []BenchResult, quiet bool) {
	if len(results) == 0 {
		fmt.Println("No results.")
		return
	}

	w := tabwriter.NewWriter(os.Stdout, 0, 0, 2, ' ', 0)
	fmt.Fprintln(w, "SERVER\tPROTO\tDOMAIN\tTYPE\tOK%\tQPS\tMIN\tAVG\tMED\tP50\tP90\tP95\tP99\tMAX\tSD\tJITTER\tHS\tSIZE\tANS\tEDNS")
	fmt.Fprintln(w, "------\t-----\t------\t----\t----\t----\t----\t----\t----\t----\t----\t----\t----\t----\t--\t------\t----\t----\t----\t----")

	for _, r := range results {
		s := r.Stats
		fmt.Fprintf(w, "%s\t%s\t%s\t%s\t%.1f\t%.1f\t%.2f\t%.2f\t%.2f\t%.2f\t%.2f\t%.2f\t%.2f\t%.2f\t%.2f\t%.2f\t%.2f\t%d\t%d\t%.1f\n",
			r.Server, r.Proto, r.Domain, r.QType,
			s.SuccessPct, s.QPS,
			s.MinMs, s.MeanMs, s.MedianMs, s.P50Ms, s.P90Ms, s.P95Ms, s.P99Ms, s.MaxMs,
			s.StdDevMs, s.JitterMs, r.Handshake, int(s.AvgSizeB), s.Answered, s.EdnsPct)
	}
	w.Flush()

	// EDNS support
	if !quiet {
		fmt.Println("\nEDNS support (EDNS0 OPT record in response):")
		for _, r := range results {
			s := r.Stats
			fmt.Printf("  %s/%s/%s/%s: %d/%d (%.1f%%)\n", r.Server, r.Proto, r.Domain, r.QType,
				s.EdnsSupported, s.Ok, s.EdnsPct)
		}
	}

	// Errors
	if !quiet {
		var hasErrs bool
		for _, r := range results {
			if r.Stats.Errors > 0 {
				if !hasErrs {
					fmt.Println("\nErrors:")
					hasErrs = true
				}
				for et, cnt := range r.Stats.ErrTypes {
					fmt.Printf("  %s/%s/%s/%s: %s x%d\n", r.Server, r.Proto, r.Domain, r.QType, et, cnt)
				}
				if r.Stats.RawErr != "" {
					fmt.Printf("      └─ %s\n", r.Stats.RawErr)
				}
			}
		}
		if !hasErrs {
			fmt.Println("\nNo errors.")
		}
	}
}

// printSummary prints a compact p95 ranking of successful runs.
// limit is the number of rows requested via -summary; it is capped at maxRows
// (the number of configured servers).
func printSummary(results []BenchResult, limit, maxRows int) {
	if limit > maxRows {
		limit = maxRows
	}

	type row struct {
		server, proto, domain              string
		okPct, med, p95, p99, jitter, edns float64
	}
	var rows []row
	for _, r := range results {
		if r.Stats.Ok == 0 {
			continue
		}
		rows = append(rows, row{
			r.Server, protoDisplay(r.Proto), r.Domain,
			r.Stats.SuccessPct, r.Stats.MedianMs, r.Stats.P95Ms, r.Stats.P99Ms,
			r.Stats.JitterMs, r.Stats.EdnsPct,
		})
	}
	sort.SliceStable(rows, func(i, j int) bool {
		if rows[i].p95 != rows[j].p95 {
			return rows[i].p95 < rows[j].p95
		}
		return rows[i].med < rows[j].med
	})

	if len(rows) == 0 {
		fmt.Println("\nNo query completed successfully.")
		return
	}
	if limit > len(rows) {
		limit = len(rows)
	}

	header := []string{"SERVER", "PROTO", "DOMAIN", "OK%", "MED", "P95", "P99", "JITTER", "EDNS"}
	table := make([][]string, 0, limit+1)
	table = append(table, header)
	for _, r := range rows[:limit] {
		table = append(table, []string{
			r.server, r.proto, r.domain,
			fmt.Sprintf("%.0f%%", r.okPct),
			formatMs(r.med), formatMs(r.p95), formatMs(r.p99), formatMs(r.jitter),
			fmt.Sprintf("%.0f%%", r.edns),
		})
	}

	widths := make([]int, len(header))
	for _, line := range table {
		for i, cell := range line {
			if len(cell) > widths[i] {
				widths[i] = len(cell)
			}
		}
	}
	total := 0
	for _, w := range widths {
		total += w
	}
	total += 2 * (len(widths) - 1)

	fmt.Println()
	for i, line := range table {
		if i == 1 {
			fmt.Println(strings.Repeat("─", total))
		}
		var b strings.Builder
		for j, cell := range line {
			if j > 0 {
				b.WriteString("  ")
			}
			b.WriteString(cell)
			if j < len(line)-1 {
				b.WriteString(strings.Repeat(" ", widths[j]-len(cell)))
			}
		}
		fmt.Println(b.String())
	}
}

func formatMs(v float64) string { return fmt.Sprintf("%.1fms", v) }

func protoDisplay(p string) string {
	switch p {
	case ProtoUDP:
		return "UDP"
	case ProtoTCP:
		return "TCP"
	case ProtoDoH:
		return "DoH"
	case ProtoH3:
		return "H3"
	case ProtoDoT:
		return "DoT"
	case ProtoDoQ:
		return "DoQ"
	}
	return p
}

func printJSON(results []BenchResult, w io.Writer) error {
	enc := json.NewEncoder(w)
	enc.SetIndent("", "  ")
	return enc.Encode(results)
}

func printCSV(results []BenchResult, w io.Writer) error {
	cw := csv.NewWriter(w)

	header := []string{
		"server", "proto", "domain", "qtype",
		"total", "ok", "errors", "success_pct",
		"min_ms", "max_ms", "mean_ms", "median_ms", "p50_ms",
		"p75_ms", "p90_ms", "p95_ms", "p99_ms", "p999_ms",
		"stddev_ms", "jitter_ms", "jitter_p95_ms",
		"handshake_ms", "handshake_p95_ms",
		"avg_size_bytes", "min_size_bytes", "max_size_bytes",
		"qps", "elapsed_ms", "answered", "edns_supported", "edns_pct", "err_types", "raw_err",
	}
	if err := cw.Write(header); err != nil {
		return err
	}

	for _, r := range results {
		s := r.Stats
		errTypes := ""
		for k, v := range s.ErrTypes {
			if errTypes != "" {
				errTypes += "; "
			}
			errTypes += fmt.Sprintf("%s x%d", k, v)
		}
		if err := cw.Write([]string{
			r.Server, r.Proto, r.Domain, r.QType,
			strconv.Itoa(s.Total), strconv.Itoa(s.Ok), strconv.Itoa(s.Errors),
			strconv.FormatFloat(s.SuccessPct, 'f', 2, 64),
			strconv.FormatFloat(s.MinMs, 'f', 2, 64), strconv.FormatFloat(s.MaxMs, 'f', 2, 64),
			strconv.FormatFloat(s.MeanMs, 'f', 2, 64), strconv.FormatFloat(s.MedianMs, 'f', 2, 64),
			strconv.FormatFloat(s.P50Ms, 'f', 2, 64),
			strconv.FormatFloat(s.P75Ms, 'f', 2, 64), strconv.FormatFloat(s.P90Ms, 'f', 2, 64),
			strconv.FormatFloat(s.P95Ms, 'f', 2, 64), strconv.FormatFloat(s.P99Ms, 'f', 2, 64),
			strconv.FormatFloat(s.P999Ms, 'f', 2, 64),
			strconv.FormatFloat(s.StdDevMs, 'f', 2, 64),
			strconv.FormatFloat(s.JitterMs, 'f', 2, 64),
			strconv.FormatFloat(s.JitterP95Ms, 'f', 2, 64),
			strconv.FormatFloat(r.Handshake, 'f', 2, 64),
			strconv.FormatFloat(s.HandshakeP95Ms, 'f', 2, 64),
			strconv.FormatFloat(s.AvgSizeB, 'f', 1, 64),
			strconv.Itoa(s.MinSizeB), strconv.Itoa(s.MaxSizeB),
			strconv.FormatFloat(s.QPS, 'f', 2, 64),
			strconv.FormatFloat(s.ElapsedMs, 'f', 1, 64),
			strconv.Itoa(s.Answered), strconv.Itoa(s.EdnsSupported), strconv.FormatFloat(s.EdnsPct, 'f', 2, 64), errTypes, s.RawErr,
		}); err != nil {
			return err
		}
	}
	cw.Flush()
	return cw.Error()
}
