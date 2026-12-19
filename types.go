package main

// ============================================================================
// Protocols
// ============================================================================

const (
	ProtoUDP = "udp"
	ProtoTCP = "tcp"
	ProtoDoH = "doh"
	ProtoDoT = "dot"
	ProtoDoQ = "doq"
	ProtoH3  = "h3"
)

// ============================================================================
// Single query result
// ============================================================================

type QueryResult struct {
	Ok        bool
	Err       string // classified error
	RawErr    string
	RttMs     float64 // pure query-response time
	SizeBytes int     // response size in bytes
	Rcode     int
	Answers   int
	Edns      bool // response carried an EDNS0 OPT record
}

// ============================================================================
// Statistics
// ============================================================================

type Stats struct {
	Server     string         `json:"server"`
	Proto      string         `json:"proto"`
	Domain     string         `json:"domain"`
	QType      string         `json:"qtype"`
	Total      int            `json:"total"`
	Ok         int            `json:"ok"`
	Errors     int            `json:"errors"`
	ErrTypes   map[string]int `json:"err_types"`
	RawErr     string         `json:"raw_err,omitempty"`
	SuccessPct float64        `json:"success_pct"`

	MinMs       float64 `json:"min_ms"`
	MaxMs       float64 `json:"max_ms"`
	MeanMs      float64 `json:"mean_ms"`
	MedianMs    float64 `json:"median_ms"`
	P50Ms       float64 `json:"p50_ms"`
	P75Ms       float64 `json:"p75_ms"`
	P90Ms       float64 `json:"p90_ms"`
	P95Ms       float64 `json:"p95_ms"`
	P99Ms       float64 `json:"p99_ms"`
	P999Ms      float64 `json:"p999_ms"`
	StdDevMs    float64 `json:"stddev_ms"`
	JitterMs    float64 `json:"jitter_ms"` // mean |rtt[i]-rtt[i-1]|
	JitterP95Ms float64 `json:"jitter_p95_ms"`

	EdnsSupported int     `json:"edns_supported"` // successful responses carrying an EDNS0 OPT record
	EdnsPct       float64 `json:"edns_pct"`       // share of successful responses with EDNS0

	HandshakeMs    float64 `json:"handshake_ms"` // mean handshake
	HandshakeP95Ms float64 `json:"handshake_p95_ms"`

	AvgSizeB float64 `json:"avg_size_bytes"`
	MinSizeB int     `json:"min_size_bytes"`
	MaxSizeB int     `json:"max_size_bytes"`

	QPS       float64 `json:"qps"`
	ElapsedMs float64 `json:"elapsed_ms"`

	Rcodes   map[string]int `json:"rcodes"`
	Answered int            `json:"answered"` // answers with a non-empty answer section
}
