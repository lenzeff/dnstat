package main

import (
	"context"
	"fmt"
	"sort"
	"sync"
	"time"
)

// ============================================================================
// Benchmark
// ============================================================================

type BenchResult struct {
	Server    string  `json:"server"`
	Proto     string  `json:"proto"`
	Domain    string  `json:"domain"`
	QType     string  `json:"qtype"`
	Handshake float64 `json:"handshake_ms"`
	Stats     *Stats  `json:"stats"`
}

func newResolver(srv ServerTarget, cfg *Config) (Resolver, error) {
	switch srv.Proto {
	case ProtoUDP:
		return NewUDPResolver(srv.Addr, cfg.Timeout), nil
	case ProtoTCP:
		return NewTCPResolver(srv.Addr, cfg.Timeout), nil
	case ProtoDoH:
		return NewDoHResolver(srv.Addr, cfg.Timeout), nil
	case ProtoDoT:
		return NewDoTResolver(srv.Addr, cfg.Timeout), nil
	case ProtoDoQ:
		return NewDoQResolver(srv.Addr, cfg.Timeout), nil
	case ProtoH3:
		return NewH3Resolver(srv.Addr, cfg.Timeout), nil
	default:
		return nil, fmt.Errorf("unknown protocol %q", srv.Proto)
	}
}

func runOne(srv ServerTarget, domain string, qt uint16, cfg *Config) BenchResult {
	res, err := newResolver(srv, cfg)
	if err != nil {
		return BenchResult{
			Server: srv.Name, Proto: srv.Proto, Domain: domain, QType: qtypeName(qt),
			Stats: &Stats{Total: cfg.Queries, Errors: cfg.Queries, ErrTypes: map[string]int{err.Error(): cfg.Queries}},
		}
	}
	defer res.Close()

	// Handshake
	handshakeMs := 0.0
	if srv.Proto != ProtoUDP {
		hctx, hcancel := context.WithTimeout(context.Background(), cfg.HandshakeTO)
		h, herr := res.Handshake(hctx)
		hcancel()
		if herr != nil {
			return BenchResult{
				Server: srv.Name, Proto: srv.Proto, Domain: domain, QType: qtypeName(qt),
				Stats: &Stats{
					Server: srv.Name, Proto: srv.Proto, Domain: domain, QType: qtypeName(qt),
					Total: cfg.Queries, Errors: cfg.Queries,
					ErrTypes: map[string]int{"handshake_" + classifyErr(herr): cfg.Queries},
					RawErr:   herr.Error(),
				},
			}
		}
		handshakeMs = h
	}

	// Warmup
	for i := 0; i < cfg.Warmup; i++ {
		wctx, wcancel := context.WithTimeout(context.Background(), cfg.Timeout)
		res.Query(wctx, domain, qt)
		wcancel()
	}

	// Query run
	results := make([]QueryResult, cfg.Queries)
	var wg sync.WaitGroup
	sem := make(chan struct{}, cfg.Concurrency)

	start := time.Now()
	for i := 0; i < cfg.Queries; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			sem <- struct{}{}
			defer func() { <-sem }()

			qctx, qcancel := context.WithTimeout(context.Background(), cfg.Timeout)
			defer qcancel()
			results[i] = res.Query(qctx, domain, qt)
		}(i)
	}
	wg.Wait()
	elapsed := time.Since(start)

	st := computeStats(srv.Name, srv.Proto, domain, qtypeName(qt), results, elapsed)
	// Handshake is measured once per run; p95 of a single measurement equals it.
	st.HandshakeMs = handshakeMs
	st.HandshakeP95Ms = handshakeMs
	return BenchResult{
		Server: srv.Name, Proto: srv.Proto, Domain: domain, QType: qtypeName(qt),
		Handshake: handshakeMs, Stats: st,
	}
}

func runBenchmark(cfg *Config) []BenchResult {
	servers := cfg.Servers

	var results []BenchResult
	var mu sync.Mutex
	var wg sync.WaitGroup

	for _, srv := range servers {
		for _, domain := range cfg.Domains {
			for _, qt := range cfg.QTypes {
				wg.Add(1)
				go func() {
					defer wg.Done()
					r := runOne(srv, domain, qt, cfg)
					mu.Lock()
					results = append(results, r)
					mu.Unlock()
				}()
			}
		}
	}
	wg.Wait()

	sort.Slice(results, func(i, j int) bool {
		a, b := results[i], results[j]
		if a.Server != b.Server {
			return a.Server < b.Server
		}
		if protoOrder(a.Proto) != protoOrder(b.Proto) {
			return protoOrder(a.Proto) < protoOrder(b.Proto)
		}
		if a.Domain != b.Domain {
			return a.Domain < b.Domain
		}
		return a.QType < b.QType
	})

	return results
}

func protoOrder(p string) int {
	order := map[string]int{ProtoUDP: 0, ProtoTCP: 1, ProtoDoH: 2, ProtoDoT: 3, ProtoDoQ: 4, ProtoH3: 5}
	if o, ok := order[p]; ok {
		return o
	}
	return 99
}
