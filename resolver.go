package main

import (
	"bytes"
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/miekg/dns"
	"github.com/quic-go/quic-go"
	"github.com/quic-go/quic-go/http3"
)

// ============================================================================
// Resolvers
// ============================================================================

type Resolver interface {
	Name() string
	Handshake(ctx context.Context) (float64, error) // ms; 0 for UDP
	Query(ctx context.Context, domain string, qtype uint16) QueryResult
	Close()
}

// --- UDP ---

type UDPResolver struct {
	server  string
	client  *dns.Client
	timeout time.Duration
}

func NewUDPResolver(server string, timeout time.Duration) *UDPResolver {
	return &UDPResolver{
		server:  server,
		client:  &dns.Client{Timeout: timeout, UDPSize: 4096},
		timeout: timeout,
	}
}

func (r *UDPResolver) Name() string { return ProtoUDP }

func (r *UDPResolver) Handshake(ctx context.Context) (float64, error) { return 0, nil }

func (r *UDPResolver) Query(ctx context.Context, domain string, qtype uint16) QueryResult {
	m := new(dns.Msg)
	m.SetQuestion(dns.Fqdn(domain), qtype)
	m.RecursionDesired = true
	m.SetEdns0(4096, false)

	start := time.Now()
	resp, _, err := r.client.Exchange(m, r.server)
	rtt := msSince(start)
	if err != nil {
		return QueryResult{Err: classifyErr(err), RawErr: err.Error(), RttMs: rtt}
	}
	packed, _ := resp.Pack()
	return QueryResult{
		Ok: true, RttMs: rtt, SizeBytes: len(packed),
		Rcode: resp.Rcode, Answers: len(resp.Answer), Edns: resp.IsEdns0() != nil,
	}
}

func (r *UDPResolver) Close() {}

// --- TCP (persistent connection, length-prefixed) ---

type TCPResolver struct {
	server  string
	timeout time.Duration
	conn    net.Conn
	mu      sync.Mutex
	queryMu sync.Mutex
}

func NewTCPResolver(server string, timeout time.Duration) *TCPResolver {
	return &TCPResolver{server: server, timeout: timeout}
}

func (r *TCPResolver) Name() string { return ProtoTCP }

func (r *TCPResolver) Handshake(ctx context.Context) (float64, error) {
	d := net.Dialer{Timeout: r.timeout}
	start := time.Now()
	conn, err := d.DialContext(ctx, "tcp", r.server)
	if err != nil {
		return 0, err
	}
	r.mu.Lock()
	r.conn = conn
	r.mu.Unlock()
	return msSince(start), nil
}

func (r *TCPResolver) Query(ctx context.Context, domain string, qtype uint16) QueryResult {
	m := new(dns.Msg)
	m.SetQuestion(dns.Fqdn(domain), qtype)
	m.RecursionDesired = true
	m.SetEdns0(4096, false)

	wire, err := m.Pack()
	if err != nil {
		return QueryResult{Err: "pack_error", RawErr: err.Error()}
	}

	r.mu.Lock()
	conn := r.conn
	r.mu.Unlock()
	if conn == nil {
		return QueryResult{Err: "no_conn", RawErr: "handshake not performed"}
	}

	r.queryMu.Lock()
	defer r.queryMu.Unlock()
	return streamQuery(conn, wire, r.timeout)
}

func (r *TCPResolver) Close() {
	r.mu.Lock()
	if r.conn != nil {
		r.conn.Close()
		r.conn = nil
	}
	r.mu.Unlock()
}

// streamQuery — request/response with a 2-byte length prefix (TCP/DoT/DoQ).
func streamQuery(c net.Conn, wire []byte, timeout time.Duration) QueryResult {
	start := time.Now()

	deadline := time.Now().Add(timeout)
	if err := c.SetDeadline(deadline); err != nil {
		return QueryResult{Err: classifyErr(err), RawErr: err.Error()}
	}

	framed := make([]byte, 2+len(wire))
	framed[0] = byte(len(wire) >> 8)
	framed[1] = byte(len(wire) & 0xff)
	copy(framed[2:], wire)

	if _, err := c.Write(framed); err != nil {
		return QueryResult{Err: classifyErr(err), RawErr: err.Error(), RttMs: msSince(start)}
	}

	hdr := make([]byte, 2)
	if _, err := io.ReadFull(c, hdr); err != nil {
		return QueryResult{Err: classifyErr(err), RawErr: err.Error(), RttMs: msSince(start)}
	}
	respLen := int(hdr[0])<<8 | int(hdr[1])
	if respLen <= 0 || respLen > 65535 {
		return QueryResult{Err: "bad_length", RawErr: fmt.Sprintf("resp len=%d", respLen), RttMs: msSince(start)}
	}
	resp := make([]byte, respLen)
	if _, err := io.ReadFull(c, resp); err != nil {
		return QueryResult{Err: classifyErr(err), RawErr: err.Error(), RttMs: msSince(start)}
	}

	rtt := msSince(start)

	var m dns.Msg
	if err := m.Unpack(resp); err != nil {
		return QueryResult{Ok: true, RttMs: rtt, SizeBytes: respLen, Err: "unpack_error", RawErr: err.Error()}
	}
	return QueryResult{
		Ok: true, RttMs: rtt, SizeBytes: respLen,
		Rcode: m.Rcode, Answers: len(m.Answer), Edns: m.IsEdns0() != nil,
	}
}

// --- DoH ---

type DoHResolver struct {
	url     string
	client  *http.Client
	timeout time.Duration
}

func NewDoHResolver(rawURL string, timeout time.Duration) *DoHResolver {
	transport := &http.Transport{
		MaxIdleConns:        16,
		MaxIdleConnsPerHost: 16,
		MaxConnsPerHost:     16,
		IdleConnTimeout:     90 * time.Second,
		TLSHandshakeTimeout: timeout,
		ForceAttemptHTTP2:   true,
		DisableCompression:  true,
	}
	return &DoHResolver{
		url:     rawURL,
		timeout: timeout,
		client:  &http.Client{Transport: transport, Timeout: timeout + 2*time.Second},
	}
}

func (r *DoHResolver) Name() string { return ProtoDoH }

func (r *DoHResolver) Handshake(ctx context.Context) (float64, error) {
	u, err := url.Parse(r.url)
	if err != nil {
		return 0, err
	}
	host := u.Host
	if !strings.Contains(host, ":") {
		if u.Scheme == "https" {
			host += ":443"
		} else {
			host += ":80"
		}
	}
	start := time.Now()
	dialer := &tls.Dialer{
		NetDialer: &net.Dialer{},
		Config:    &tls.Config{ServerName: u.Hostname(), MinVersion: tls.VersionTLS12},
	}
	conn, err := dialer.DialContext(ctx, "tcp", host)
	if err != nil {
		return 0, err
	}
	conn.Close()
	return msSince(start), nil
}

func (r *DoHResolver) Query(ctx context.Context, domain string, qtype uint16) QueryResult {
	m := new(dns.Msg)
	m.SetQuestion(dns.Fqdn(domain), qtype)
	m.RecursionDesired = true
	m.SetEdns0(4096, false)

	wire, err := m.Pack()
	if err != nil {
		return QueryResult{Err: "pack_error", RawErr: err.Error()}
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, r.url, bytes.NewReader(wire))
	if err != nil {
		return QueryResult{Err: classifyErr(err), RawErr: err.Error()}
	}
	req.Header.Set("Content-Type", "application/dns-message")
	req.Header.Set("Accept", "application/dns-message")

	start := time.Now()
	resp, err := r.client.Do(req)
	if err != nil {
		return QueryResult{Err: classifyErr(err), RawErr: err.Error(), RttMs: msSince(start)}
	}
	defer resp.Body.Close()

	body, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	rtt := msSince(start)
	if err != nil {
		return QueryResult{Err: classifyErr(err), RawErr: err.Error(), RttMs: rtt}
	}
	if resp.StatusCode != http.StatusOK {
		return QueryResult{Err: fmt.Sprintf("http_%d", resp.StatusCode), RawErr: resp.Status, RttMs: rtt}
	}

	var out dns.Msg
	if err := out.Unpack(body); err != nil {
		return QueryResult{Ok: true, RttMs: rtt, SizeBytes: len(body), Err: "unpack_error", RawErr: err.Error()}
	}
	return QueryResult{
		Ok: true, RttMs: rtt, SizeBytes: len(body),
		Rcode: out.Rcode, Answers: len(out.Answer), Edns: out.IsEdns0() != nil,
	}
}

func (r *DoHResolver) Close() { r.client.CloseIdleConnections() }

// --- DoT ---

type DoTResolver struct {
	server  string
	timeout time.Duration
	conn    *tls.Conn
	mu      sync.Mutex
	queryMu sync.Mutex
}

func NewDoTResolver(server string, timeout time.Duration) *DoTResolver {
	return &DoTResolver{server: server, timeout: timeout}
}

func (r *DoTResolver) Name() string { return ProtoDoT }

func (r *DoTResolver) Handshake(ctx context.Context) (float64, error) {
	dialer := &tls.Dialer{
		NetDialer: &net.Dialer{Timeout: r.timeout},
		Config: &tls.Config{
			ServerName: hostOnly(r.server),
			MinVersion: tls.VersionTLS12,
		},
	}
	start := time.Now()
	rawConn, err := dialer.DialContext(ctx, "tcp", r.server)
	if err != nil {
		return 0, err
	}
	conn, ok := rawConn.(*tls.Conn)
	if !ok {
		conn.Close()
		return 0, errors.New("failed to obtain a TLS connection")
	}
	r.mu.Lock()
	r.conn = conn
	r.mu.Unlock()
	return msSince(start), nil
}

func (r *DoTResolver) Query(ctx context.Context, domain string, qtype uint16) QueryResult {
	m := new(dns.Msg)
	m.SetQuestion(dns.Fqdn(domain), qtype)
	m.RecursionDesired = true
	m.SetEdns0(4096, false)

	wire, err := m.Pack()
	if err != nil {
		return QueryResult{Err: "pack_error", RawErr: err.Error()}
	}

	r.mu.Lock()
	conn := r.conn
	r.mu.Unlock()
	if conn == nil {
		return QueryResult{Err: "no_conn", RawErr: "handshake not performed"}
	}

	r.queryMu.Lock()
	defer r.queryMu.Unlock()
	return streamQuery(conn, wire, r.timeout)
}

func (r *DoTResolver) Close() {
	r.mu.Lock()
	if r.conn != nil {
		r.conn.Close()
		r.conn = nil
	}
	r.mu.Unlock()
}

// --- DoQ ---

type DoQResolver struct {
	server  string
	timeout time.Duration
	conn    quic.Connection
	mu      sync.Mutex
}

func NewDoQResolver(server string, timeout time.Duration) *DoQResolver {
	return &DoQResolver{server: server, timeout: timeout}
}

func (r *DoQResolver) Name() string { return ProtoDoQ }

func (r *DoQResolver) Handshake(ctx context.Context) (float64, error) {
	tlsConf := &tls.Config{
		ServerName: hostOnly(r.server),
		MinVersion: tls.VersionTLS13,
		NextProtos: []string{"doq"},
	}
	start := time.Now()
	conn, err := quic.DialAddr(ctx, r.server, tlsConf, &quic.Config{
		MaxIdleTimeout: 30 * time.Second,
	})
	if err != nil {
		return 0, err
	}
	r.mu.Lock()
	r.conn = conn
	r.mu.Unlock()
	return msSince(start), nil
}

func (r *DoQResolver) Query(ctx context.Context, domain string, qtype uint16) QueryResult {
	m := new(dns.Msg)
	m.SetQuestion(dns.Fqdn(domain), qtype)
	m.Id = 0
	m.RecursionDesired = true
	m.SetEdns0(4096, false)

	wire, err := m.Pack()
	if err != nil {
		return QueryResult{Err: "pack_error", RawErr: err.Error()}
	}

	r.mu.Lock()
	conn := r.conn
	r.mu.Unlock()
	if conn == nil {
		return QueryResult{Err: "no_conn", RawErr: "handshake not performed"}
	}

	start := time.Now()
	qctx, cancel := context.WithTimeout(ctx, r.timeout)
	defer cancel()

	stream, err := conn.OpenStreamSync(qctx)
	if err != nil {
		return QueryResult{Err: classifyErr(err), RawErr: err.Error(), RttMs: msSince(start)}
	}
	// Bound reads/writes by the per-query timeout: QUIC stream I/O does not
	// observe the context, only deadlines.
	deadline := time.Now().Add(r.timeout)
	if err := stream.SetReadDeadline(deadline); err != nil {
		stream.CancelRead(0x2)
		stream.CancelWrite(0x2)
		return QueryResult{Err: classifyErr(err), RawErr: err.Error(), RttMs: msSince(start)}
	}
	if err := stream.SetWriteDeadline(deadline); err != nil {
		stream.CancelRead(0x2)
		stream.CancelWrite(0x2)
		return QueryResult{Err: classifyErr(err), RawErr: err.Error(), RttMs: msSince(start)}
	}
	framed := make([]byte, 2+len(wire))
	framed[0] = byte(len(wire) >> 8)
	framed[1] = byte(len(wire) & 0xff)
	copy(framed[2:], wire)

	if _, err := stream.Write(framed); err != nil {
		stream.CancelWrite(0x2)
		stream.CancelRead(0x2)
		return QueryResult{Err: classifyErr(err), RawErr: err.Error(), RttMs: msSince(start)}
	}
	if err := stream.Close(); err != nil {
		stream.CancelRead(0x2)
		return QueryResult{Err: classifyErr(err), RawErr: err.Error(), RttMs: msSince(start)}
	}

	hdr := make([]byte, 2)
	if _, err := io.ReadFull(stream, hdr); err != nil {
		return QueryResult{Err: classifyErr(err), RawErr: err.Error(), RttMs: msSince(start)}
	}
	respLen := int(hdr[0])<<8 | int(hdr[1])
	if respLen <= 0 || respLen > 65535 {
		return QueryResult{Err: "bad_length", RawErr: fmt.Sprintf("resp len=%d", respLen), RttMs: msSince(start)}
	}
	resp := make([]byte, respLen)
	if _, err := io.ReadFull(stream, resp); err != nil {
		return QueryResult{Err: classifyErr(err), RawErr: err.Error(), RttMs: msSince(start)}
	}

	rtt := msSince(start)
	var out dns.Msg
	if err := out.Unpack(resp); err != nil {
		return QueryResult{Ok: true, RttMs: rtt, SizeBytes: respLen, Err: "unpack_error", RawErr: err.Error()}
	}
	return QueryResult{
		Ok: true, RttMs: rtt, SizeBytes: respLen,
		Rcode: out.Rcode, Answers: len(out.Answer), Edns: out.IsEdns0() != nil,
	}
}

func (r *DoQResolver) Close() {
	r.mu.Lock()
	conn := r.conn
	r.conn = nil
	r.mu.Unlock()
	if conn != nil {
		conn.CloseWithError(0, "bye")
	}
}

// --- H3 (DoH over HTTP/3) ---

type H3Resolver struct {
	url     string
	client  *http.Client
	timeout time.Duration
}

func NewH3Resolver(rawURL string, timeout time.Duration) *H3Resolver {
	u, err := url.Parse(rawURL)
	if err != nil {
		return &H3Resolver{url: rawURL, timeout: timeout}
	}
	host := u.Hostname()
	transport := &http3.Transport{
		TLSClientConfig: &tls.Config{
			ServerName: host,
			MinVersion: tls.VersionTLS13,
		},
		QUICConfig: &quic.Config{
			MaxIdleTimeout: 30 * time.Second,
		},
		DisableCompression: true,
	}
	return &H3Resolver{
		url:     rawURL,
		timeout: timeout,
		client:  &http.Client{Transport: transport, Timeout: timeout + 2*time.Second},
	}
}

func (r *H3Resolver) Name() string { return ProtoH3 }

func (r *H3Resolver) Handshake(ctx context.Context) (float64, error) {
	// Warmup: trigger the QUIC handshake via a HEAD request.
	req, err := http.NewRequestWithContext(ctx, http.MethodHead, r.url, nil)
	if err != nil {
		return 0, err
	}
	start := time.Now()
	resp, err := r.client.Do(req)
	if err != nil {
		return 0, err
	}
	resp.Body.Close()
	return msSince(start), nil
}

func (r *H3Resolver) Query(ctx context.Context, domain string, qtype uint16) QueryResult {
	m := new(dns.Msg)
	m.SetQuestion(dns.Fqdn(domain), qtype)
	m.RecursionDesired = true
	m.SetEdns0(4096, false)

	wire, err := m.Pack()
	if err != nil {
		return QueryResult{Err: "pack_error", RawErr: err.Error()}
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, r.url, bytes.NewReader(wire))
	if err != nil {
		return QueryResult{Err: classifyErr(err), RawErr: err.Error()}
	}
	req.Header.Set("Content-Type", "application/dns-message")
	req.Header.Set("Accept", "application/dns-message")

	start := time.Now()
	resp, err := r.client.Do(req)
	if err != nil {
		return QueryResult{Err: classifyErr(err), RawErr: err.Error(), RttMs: msSince(start)}
	}
	defer resp.Body.Close()

	body, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	rtt := msSince(start)
	if err != nil {
		return QueryResult{Err: classifyErr(err), RawErr: err.Error(), RttMs: rtt}
	}
	if resp.StatusCode != http.StatusOK {
		return QueryResult{Err: fmt.Sprintf("http_%d", resp.StatusCode), RawErr: resp.Status, RttMs: rtt}
	}

	var out dns.Msg
	if err := out.Unpack(body); err != nil {
		return QueryResult{Ok: true, RttMs: rtt, SizeBytes: len(body), Err: "unpack_error", RawErr: err.Error()}
	}
	return QueryResult{
		Ok: true, RttMs: rtt, SizeBytes: len(body),
		Rcode: out.Rcode, Answers: len(out.Answer), Edns: out.IsEdns0() != nil,
	}
}

func (r *H3Resolver) Close() { r.client.CloseIdleConnections() }

// ============================================================================
// Utilities
// ============================================================================

func msSince(t time.Time) float64 { return float64(time.Since(t).Microseconds()) / 1000.0 }

func hostOnly(addr string) string {
	if h, _, err := net.SplitHostPort(addr); err == nil {
		return h
	}
	return addr
}
