package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"math"
	"net"
	"os"
	"sort"
	"strings"
	"time"

	"github.com/miekg/dns"
)

// ============================================================================
// Statistics
// ============================================================================

func computeStats(server, proto, domain, qtype string, results []QueryResult, elapsed time.Duration) *Stats {
	s := &Stats{
		Server:   server,
		Proto:    proto,
		Domain:   domain,
		QType:    qtype,
		ErrTypes: map[string]int{},
		Rcodes:   map[string]int{},
	}

	var rtts []float64
	var sizes []int

	for _, r := range results {
		s.Total++
		if r.Err != "" {
			s.Errors++
			s.ErrTypes[r.Err]++
			continue
		}
		s.Ok++
		rtts = append(rtts, r.RttMs)
		sizes = append(sizes, r.SizeBytes)
		if r.Rcode >= 0 {
			s.Rcodes[rcodeName(r.Rcode)]++
		}
		if r.Answers > 0 {
			s.Answered++
		}
		if r.Edns {
			s.EdnsSupported++
		}
	}

	if s.Ok > 0 {
		s.EdnsPct = float64(s.EdnsSupported) / float64(s.Ok) * 100
	}

	if s.Total > 0 {
		s.SuccessPct = float64(s.Ok) / float64(s.Total) * 100
	}

	if len(rtts) > 0 {
		sorted := append([]float64(nil), rtts...)
		sort.Float64s(sorted)
		s.MinMs = sorted[0]
		s.MaxMs = sorted[len(sorted)-1]
		s.MeanMs = mean(rtts)
		s.MedianMs = percentile(sorted, 50)
		s.P50Ms = percentile(sorted, 50)
		s.P75Ms = percentile(sorted, 75)
		s.P90Ms = percentile(sorted, 90)
		s.P95Ms = percentile(sorted, 95)
		s.P99Ms = percentile(sorted, 99)
		s.P999Ms = percentile(sorted, 99.9)
		s.StdDevMs = stddev(rtts, s.MeanMs)

		if len(rtts) > 1 {
			var jsum float64
			jitterVals := make([]float64, 0, len(rtts)-1)
			for i := 1; i < len(rtts); i++ {
				d := math.Abs(rtts[i] - rtts[i-1])
				jsum += d
				jitterVals = append(jitterVals, d)
			}
			s.JitterMs = jsum / float64(len(rtts)-1)
			sort.Float64s(jitterVals)
			s.JitterP95Ms = percentile(jitterVals, 95)
		}

		if len(sizes) > 0 {
			s.AvgSizeB = mean(intsToFloats(sizes))
			sort.Ints(sizes)
			s.MinSizeB = sizes[0]
			s.MaxSizeB = sizes[len(sizes)-1]
		}
	}

	if elapsed > 0 {
		s.ElapsedMs = float64(elapsed.Microseconds()) / 1000.0
		s.QPS = float64(s.Total) / elapsed.Seconds()
	}

	return s
}

func mean(v []float64) float64 {
	if len(v) == 0 {
		return 0
	}
	var s float64
	for _, x := range v {
		s += x
	}
	return s / float64(len(v))
}

func intsToFloats(v []int) []float64 {
	out := make([]float64, len(v))
	for i, x := range v {
		out[i] = float64(x)
	}
	return out
}

func stddev(v []float64, mu float64) float64 {
	if len(v) == 0 {
		return 0
	}
	var s float64
	for _, x := range v {
		s += (x - mu) * (x - mu)
	}
	return math.Sqrt(s / float64(len(v)))
}

func percentile(sorted []float64, p float64) float64 {
	if len(sorted) == 0 {
		return 0
	}
	rank := p / 100 * float64(len(sorted)-1)
	lo := int(math.Floor(rank))
	hi := int(math.Ceil(rank))
	if lo >= len(sorted) {
		lo = len(sorted) - 1
	}
	if hi >= len(sorted) {
		hi = len(sorted) - 1
	}
	if lo == hi {
		return sorted[lo]
	}
	frac := rank - float64(lo)
	return sorted[lo]*(1-frac) + sorted[hi]*frac
}

func rcodeName(code int) string {
	if s, ok := dns.RcodeToString[code]; ok {
		return s
	}
	return fmt.Sprintf("RCODE%d", code)
}

func classifyErr(err error) string {
	if err == nil {
		return ""
	}
	switch {
	case errors.Is(err, context.DeadlineExceeded), errors.Is(err, os.ErrDeadlineExceeded):
		return "timeout"
	case errors.Is(err, context.Canceled):
		return "canceled"
	case errors.Is(err, io.EOF), strings.Contains(err.Error(), "EOF"):
		return "eof"
	case errors.Is(err, net.ErrClosed):
		return "conn_closed"
	case strings.Contains(err.Error(), "connection refused"):
		return "refused"
	case strings.Contains(err.Error(), "no such host"):
		return "dns_fail"
	case strings.Contains(err.Error(), "network is unreachable"):
		return "unreachable"
	case strings.Contains(err.Error(), "i/o timeout"):
		return "io_timeout"
	case strings.Contains(err.Error(), "handshake"):
		return "tls_handshake"
	case strings.Contains(err.Error(), "certificate"):
		return "tls_cert"
	case strings.Contains(err.Error(), "connection reset"):
		return "reset"
	default:
		return "other"
	}
}
