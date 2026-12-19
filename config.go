package main

import (
	"fmt"
	"net"
	"net/url"
	"strings"
	"time"

	"github.com/miekg/dns"
)

// ============================================================================
// Configuration
// ============================================================================

type Config struct {
	ServersRaw string // "udp://host[:port],tcp://host2[:port],..."
	DomainsRaw string // comma-separated domains
	TypesRaw   string // comma-separated record types

	Servers     []ServerTarget // parsed servers
	Domains     []string       // parsed domains
	QTypes      []uint16       // record types
	Queries     int            // queries per (server, domain, type)
	Warmup      int            // warmup
	Timeout     time.Duration  // per-query timeout
	HandshakeTO time.Duration  // handshake timeout
	Concurrency int            // parallel queries inside a run
	Summary     int            // compact latency summary rows (0 disables)
	JSON        bool           // JSON output
	CSV         bool           // CSV output
	Out         string         // output file (only with JSON or CSV)
	Quiet       bool
	Help        bool
}

// ServerTarget is a single DNS server described by a URI:
//
//	udp://host[:port]      — UDP DNS
//	tcp://host[:port]      — TCP DNS
//	tls://host[:port]      — DoT (DNS over TLS)
//	https://host/path      — DoH (DNS over HTTPS)
//	h3://host/path         — DoH over HTTP/3
//	quic://host[:port]     — DoQ (DNS over QUIC)
type ServerTarget struct {
	Name  string // host (or host:port for non-HTTP protocols)
	Proto string // udp, tcp, dot, doh, h3, doq
	Addr  string // host:port (or full URL for doh/h3)
}

// ============================================================================
// Parsers
// ============================================================================

func parseServersWithErrors(specs []string) ([]ServerTarget, []error) {
	var servers []ServerTarget
	var errs []error
	for _, spec := range specs {
		spec = strings.TrimSpace(spec)
		if spec == "" {
			continue
		}
		target, err := parseServerURI(spec)
		if err != nil {
			errs = append(errs, err)
			continue
		}
		servers = append(servers, target)
	}
	return servers, errs
}

// parseServerURI parses a server URI into a ServerTarget.
func parseServerURI(spec string) (ServerTarget, error) {
	u, err := url.Parse(spec)
	if err != nil {
		return ServerTarget{}, fmt.Errorf("invalid server URI %q: %w", spec, err)
	}
	if u.User != nil {
		return ServerTarget{}, fmt.Errorf("credentials are not allowed in server URI %q", spec)
	}
	host := u.Hostname()
	if host == "" {
		return ServerTarget{}, fmt.Errorf("invalid server URI %q: missing host", spec)
	}
	port := u.Port()
	if u.Hostname() != "" && u.Port() == "" && strings.Contains(u.Host, ":") && !strings.HasSuffix(u.Host, "]") {
		return ServerTarget{}, fmt.Errorf("invalid port in server URI %q", spec)
	}
	switch u.Scheme {
	case "udp":
		if u.Path != "" || u.RawQuery != "" || u.Fragment != "" {
			return ServerTarget{}, fmt.Errorf("unexpected path, query, or fragment in server URI %q", spec)
		}
		if port == "" {
			port = "53"
		}
		return ServerTarget{Name: host, Proto: ProtoUDP, Addr: net.JoinHostPort(host, port)}, nil
	case "tcp":
		if u.Path != "" || u.RawQuery != "" || u.Fragment != "" {
			return ServerTarget{}, fmt.Errorf("unexpected path, query, or fragment in server URI %q", spec)
		}
		if port == "" {
			port = "53"
		}
		return ServerTarget{Name: host, Proto: ProtoTCP, Addr: net.JoinHostPort(host, port)}, nil
	case "tls":
		if u.Path != "" || u.RawQuery != "" || u.Fragment != "" {
			return ServerTarget{}, fmt.Errorf("unexpected path, query, or fragment in server URI %q", spec)
		}
		if port == "" {
			port = "853"
		}
		return ServerTarget{Name: host, Proto: ProtoDoT, Addr: net.JoinHostPort(host, port)}, nil
	case "quic":
		if u.Path != "" || u.RawQuery != "" || u.Fragment != "" {
			return ServerTarget{}, fmt.Errorf("unexpected path, query, or fragment in server URI %q", spec)
		}
		if port == "" {
			port = "853"
		}
		return ServerTarget{Name: host, Proto: ProtoDoQ, Addr: net.JoinHostPort(host, port)}, nil
	case "https":
		if u.Path == "" {
			return ServerTarget{}, fmt.Errorf("DoH requires a path (https://host/path), got %q", spec)
		}
		if port == "" {
			port = "443"
		}
		u.Scheme = "https"
		u.Host = net.JoinHostPort(host, port)
		return ServerTarget{Name: host, Proto: ProtoDoH, Addr: u.String()}, nil
	case "h3":
		if u.Path == "" {
			return ServerTarget{}, fmt.Errorf("H3 requires a path (h3://host/path), got %q", spec)
		}
		if port == "" {
			port = "443"
		}
		u.Scheme = "https"
		u.Host = net.JoinHostPort(host, port)
		return ServerTarget{Name: host, Proto: ProtoH3, Addr: u.String()}, nil
	default:
		return ServerTarget{}, fmt.Errorf("unsupported server scheme %q (use udp://, tcp://, tls://, https://, h3://, quic://)", u.Scheme)
	}
}

var qtypeNames = map[string]uint16{
	"A": dns.TypeA, "AAAA": dns.TypeAAAA, "MX": dns.TypeMX,
	"CNAME": dns.TypeCNAME, "TXT": dns.TypeTXT, "NS": dns.TypeNS,
	"SOA": dns.TypeSOA, "PTR": dns.TypePTR, "SRV": dns.TypeSRV,
}

func parseQueryTypes(spec string) []uint16 {
	var out []uint16
	for _, t := range strings.Split(spec, ",") {
		t = strings.TrimSpace(strings.ToUpper(t))
		if qt, ok := qtypeNames[t]; ok {
			out = append(out, qt)
		}
	}
	if len(out) == 0 {
		out = []uint16{dns.TypeA}
	}
	return out
}

func qtypeName(t uint16) string {
	for name, qt := range qtypeNames {
		if qt == t {
			return name
		}
	}
	return dns.TypeToString[t]
}
