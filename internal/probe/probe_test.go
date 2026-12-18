package probe

import (
	"context"
	"net"
	"net/http"
	"net/http/httptest"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestGetConfig(t *testing.T) {
	tests := []struct {
		name      string
		probeType string
		address   string
		wantErr   bool
		check     func(*testing.T, Config)
	}{
		{
			name:      "Valid Ping",
			probeType: "ping",
			address:   "1.1.1.1",
			wantErr:   false,
			check: func(t *testing.T, c Config) {
				if c.Type != "ping" {
					t.Errorf("expected type ping, got %s", c.Type)
				}
				if c.Command != "ping" {
					t.Errorf("expected command ping, got %s", c.Command)
				}
				args := c.Args
				if len(args) < 3 || args[1] != "1" {
					t.Errorf("expected -c 1, got %v", args)
				}
				if !slices.Contains(args, "--") {
					t.Errorf("expected '--' separator in ping args, got %v", args)
				}
				wantArgs := []string{"-c", "1", "--", "1.1.1.1"}
				if !reflect.DeepEqual(args, wantArgs) {
					t.Errorf("expected args %v, got %v", wantArgs, args)
				}
			},
		},
		{
			name:      "Ping Flag Injection Rejected",
			probeType: "ping",
			address:   "-f",
			wantErr:   true,
			check:     nil,
		},
		{
			name:      "Ping Flag Injection With Leading Whitespace Rejected",
			probeType: "ping",
			address:   "  -c 10",
			wantErr:   true,
			check:     nil,
		},
		{
			name:      "Valid HTTP",
			probeType: "http",
			address:   "http://google.com",
			wantErr:   false,
			check: func(t *testing.T, c Config) {
				if c.Type != "http" {
					t.Errorf("expected type http, got %s", c.Type)
				}
				if c.Command != "" {
					t.Errorf("expected empty command for http, got %s", c.Command)
				}
			},
		},
		{
			name:      "Valid DNS",
			probeType: "dns",
			address:   "8.8.8.8",
			wantErr:   false,
			check: func(t *testing.T, c Config) {
				if c.Type != "dns" {
					t.Errorf("expected type dns, got %s", c.Type)
				}
				if c.Command != "" {
					t.Errorf("expected empty command for dns, got %s", c.Command)
				}
				if c.Address != "8.8.8.8" {
					t.Errorf("expected address 8.8.8.8, got %s", c.Address)
				}
			},
		},
		{
			name:      "Invalid Type",
			probeType: "rm -rf /",
			address:   "localhost",
			wantErr:   true,
			check:     nil,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := GetConfig(tt.probeType, tt.address)
			if (err != nil) != tt.wantErr {
				t.Errorf("GetConfig() error = %v, wantErr %v", err, tt.wantErr)
				return
			}
			if !tt.wantErr && tt.check != nil {
				tt.check(t, got)
			}
		})
	}
}

func TestRunDNS(t *testing.T) {
	// This test relies on external connectivity and a working DNS server at 8.8.8.8.
	// In a purely hermetic environment, this should be mocked, but for now we test broadly.
	if testing.Short() {
		t.Skip("skipping network test in short mode")
	}

	cfg := Config{
		Type:    "dns",
		Address: "8.8.8.8",
		Timeout: 2 * time.Second,
	}

	// We pass a context with timeout to Run mainly via cfg.Timeout, but Run creates its own child context.
	// Actually typical use is:
	// val, err := Run(cfg)

	start := time.Now()
	val, err := Run(cfg)
	elapsed := time.Since(start)

	if err != nil {
		t.Fatalf("Run(dns) failed: %v", err)
	}

	if val <= 0 {
		t.Errorf("expected positive latency, got %v", val)
	}

	// Verify we didn't just sleep and return 0
	t.Logf("DNS Probe took %v ns (%.2f ms), total test time %v", val, val/1e6, elapsed)
}

func TestRunDNS_LookupIP_Integration(t *testing.T) {
	// Explicitly verify runDNS acts as expected with the new code path
	// This calls the internal runDNS function if we export it or just via Run.
	// Since runDNS is unexported, we test via Run.

	cfg := Config{
		Type:    "dns",
		Address: "1.1.1.1", // Cloudflare
		Timeout: 2 * time.Second,
	}

	val, err := Run(cfg)
	if err != nil {
		t.Fatalf("Run(dns) failed against 1.1.1.1: %v", err)
	}
	t.Logf("DNS Probe -> 1.1.1.1 took %.2f ms", val/1e6)
}

func TestNormalizeHTTPAddress(t *testing.T) {
	tests := []struct {
		name string
		in   string
		want string
	}{
		{name: "hostname starting with http", in: "httpbin.org", want: "http://httpbin.org"},
		{name: "hostname starting with http and path", in: "httpstat.us/200", want: "http://httpstat.us/200"},
		{name: "plain hostname", in: "example.com", want: "http://example.com"},
		{name: "http scheme", in: "http://example.com", want: "http://example.com"},
		{name: "https scheme", in: "https://example.com", want: "https://example.com"},
		{name: "uppercase HTTPS scheme", in: "HTTPS://example.com", want: "HTTPS://example.com"},
		{name: "mixed case HTTP scheme", in: "Http://example.com/health", want: "Http://example.com/health"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := normalizeHTTPAddress(tt.in); got != tt.want {
				t.Errorf("normalizeHTTPAddress(%q) = %q, want %q", tt.in, got, tt.want)
			}
		})
	}
}

func TestRunHTTP_LocalServer(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("pong"))
	}))
	defer srv.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()

	t.Run("with scheme", func(t *testing.T) {
		val, err := runHTTP(ctx, srv.URL)
		if err != nil {
			t.Fatalf("runHTTP(%q) error = %v", srv.URL, err)
		}
		if val <= 0 {
			t.Errorf("expected positive latency, got %v", val)
		}
	})

	t.Run("without scheme", func(t *testing.T) {
		addr := strings.TrimPrefix(srv.URL, "http://")
		val, err := runHTTP(ctx, addr)
		if err != nil {
			t.Fatalf("runHTTP(%q) error = %v", addr, err)
		}
		if val <= 0 {
			t.Errorf("expected positive latency, got %v", val)
		}
	})
}

func TestFormatDNSAddress(t *testing.T) {
	tests := []struct {
		name string
		in   string
		want string
	}{
		{name: "IPv4 without port", in: "8.8.8.8", want: "8.8.8.8:53"},
		{name: "IPv4 with port", in: "8.8.8.8:5353", want: "8.8.8.8:5353"},
		{name: "hostname without port", in: "dns.google", want: "dns.google:53"},
		{name: "hostname with port", in: "dns.google:5353", want: "dns.google:5353"},
		{name: "bare IPv6", in: "2001:4860:4860::8888", want: "[2001:4860:4860::8888]:53"},
		{name: "bare IPv6 loopback", in: "::1", want: "[::1]:53"},
		{name: "bracketed IPv6 without port", in: "[::1]", want: "[::1]:53"},
		{name: "bracketed IPv6 with port", in: "[::1]:5353", want: "[::1]:5353"},
		{name: "bracketed full IPv6 with port", in: "[2001:4860:4860::8888]:53", want: "[2001:4860:4860::8888]:53"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := formatDNSAddress(tt.in); got != tt.want {
				t.Errorf("formatDNSAddress(%q) = %q, want %q", tt.in, got, tt.want)
			}
		})
	}
}

func startMockDNSServer(network, listenAddr string) (string, func(), error) {
	pc, err := net.ListenPacket(network, listenAddr)
	if err != nil {
		return "", nil, err
	}

	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		buf := make([]byte, 512)
		for {
			n, remoteAddr, err := pc.ReadFrom(buf)
			if err != nil {
				return
			}
			if n < 12 {
				continue
			}
			// Build a valid DNS response echoing txID and question with RCODE=0.
			resp := make([]byte, 12, n)
			resp[0] = buf[0]
			resp[1] = buf[1]
			resp[2] = 0x81 // QR=1, RD=1
			resp[3] = 0x80 // RA=1, RCODE=0
			resp[4] = buf[4]
			resp[5] = buf[5]
			resp = append(resp, buf[12:n]...)
			_, _ = pc.WriteTo(resp, remoteAddr)
		}
	}()

	closeFn := func() {
		_ = pc.Close()
		wg.Wait()
	}
	return pc.LocalAddr().String(), closeFn, nil
}

func TestRunDNS_LocalMockServer(t *testing.T) {
	t.Run("IPv4 loopback", func(t *testing.T) {
		addr, closeSrv, err := startMockDNSServer("udp4", "127.0.0.1:0")
		if err != nil {
			t.Fatalf("failed to start mock IPv4 DNS server: %v", err)
		}
		defer closeSrv()

		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()

		val, err := runDNS(ctx, addr)
		if err != nil {
			t.Fatalf("runDNS(%q) error = %v", addr, err)
		}
		if val <= 0 {
			t.Errorf("expected positive latency, got %v", val)
		}
	})

	t.Run("IPv6 loopback", func(t *testing.T) {
		addr, closeSrv, err := startMockDNSServer("udp6", "[::1]:0")
		if err != nil {
			t.Skipf("IPv6 loopback unavailable: %v", err)
		}
		defer closeSrv()

		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()

		val, err := runDNS(ctx, addr)
		if err != nil {
			t.Fatalf("runDNS(%q) error = %v", addr, err)
		}
		if val <= 0 {
			t.Errorf("expected positive latency, got %v", val)
		}
	})
}

func TestBuildPingArgs(t *testing.T) {
	t.Run("inserts -W before -- without mutating caller slice", func(t *testing.T) {
		backing := make([]string, 4, 8)
		copy(backing, []string{"-c", "1", "--", "1.1.1.1"})
		origCopy := append([]string(nil), backing...)

		cfg := Config{
			Type:    "ping",
			Command: "ping",
			Args:    backing,
			Timeout: 2500 * time.Millisecond,
		}

		got := buildPingArgs(cfg)
		want := []string{"-c", "1", "-W", "3", "--", "1.1.1.1"}
		if !reflect.DeepEqual(got, want) {
			t.Errorf("buildPingArgs() = %v, want %v", got, want)
		}
		if !reflect.DeepEqual(backing, origCopy) {
			t.Errorf("caller Args slice was mutated: got %v, want %v", backing, origCopy)
		}
		// Ensure extra backing array elements were not touched either.
		fullBacking := backing[:cap(backing)]
		for i := len(backing); i < len(fullBacking); i++ {
			if fullBacking[i] != "" {
				t.Errorf("caller backing array index %d was mutated to %q", i, fullBacking[i])
			}
		}
	})

	t.Run("sub-second timeout rounds up to 1s", func(t *testing.T) {
		cfg, err := GetConfig("ping", "1.1.1.1")
		if err != nil {
			t.Fatalf("GetConfig() error = %v", err)
		}
		cfg.Timeout = 250 * time.Millisecond

		got := buildPingArgs(cfg)
		want := []string{"-c", "1", "-W", "1", "--", "1.1.1.1"}
		if !reflect.DeepEqual(got, want) {
			t.Errorf("buildPingArgs() = %v, want %v", got, want)
		}
	})

	t.Run("zero timeout leaves args unchanged", func(t *testing.T) {
		cfg, err := GetConfig("ping", "1.1.1.1")
		if err != nil {
			t.Fatalf("GetConfig() error = %v", err)
		}
		cfg.Timeout = 0

		got := buildPingArgs(cfg)
		want := []string{"-c", "1", "--", "1.1.1.1"}
		if !reflect.DeepEqual(got, want) {
			t.Errorf("buildPingArgs() = %v, want %v", got, want)
		}
	})

	t.Run("non-ping command leaves args unchanged", func(t *testing.T) {
		cfg := Config{
			Type:    "ping",
			Command: "custom-ping",
			Args:    []string{"-c", "1", "--", "1.1.1.1"},
			Timeout: 5 * time.Second,
		}

		got := buildPingArgs(cfg)
		want := []string{"-c", "1", "--", "1.1.1.1"}
		if !reflect.DeepEqual(got, want) {
			t.Errorf("buildPingArgs() = %v, want %v", got, want)
		}
	})

	t.Run("inserts -W when -- separator is absent", func(t *testing.T) {
		cfg := Config{
			Type:    "ping",
			Command: "ping",
			Args:    []string{"-c", "1", "1.1.1.1"},
			Timeout: 4 * time.Second,
		}

		got := buildPingArgs(cfg)
		want := []string{"-W", "4", "-c", "1", "1.1.1.1"}
		if !reflect.DeepEqual(got, want) {
			t.Errorf("buildPingArgs() = %v, want %v", got, want)
		}
	})
}

func TestRunCommand_PingPacketLossClassifiedAsTimeout(t *testing.T) {
	tests := []struct {
		name   string
		output string
	}{
		{
			name:   "100 percent packet loss and 0 received",
			output: "1 packets transmitted, 0 received, 100%% packet loss",
		},
		{
			name:   "0 received only",
			output: "1 packets transmitted, 0 received",
		},
		{
			name:   "100 percent packet loss only",
			output: "1 packets transmitted, 100%% packet loss",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cfg := Config{
				Type:       "ping",
				Command:    "sh",
				Args:       []string{"-c", "printf '" + tt.output + `\n'; exit 1`},
				Pattern:    "time=(?P<val>[0-9.]+) ms",
				Multiplier: 1000000,
				Timeout:    5 * time.Second,
			}

			ctx, cancel := context.WithTimeout(context.Background(), cfg.Timeout)
			defer cancel()

			_, err := runCommand(ctx, cfg)
			if err == nil {
				t.Fatal("expected error for packet loss, got nil")
			}
			if !strings.Contains(err.Error(), "probe timed out") {
				t.Errorf("expected error to contain %q, got %q", "probe timed out", err.Error())
			}
		})
	}
}

func TestRunCommand_PingNonTimeoutFailureNotMisclassified(t *testing.T) {
	cfg := Config{
		Type:       "ping",
		Command:    "sh",
		Args:       []string{"-c", `printf 'ping: nonexistent.invalid: Name or service not known\n'; exit 2`},
		Pattern:    "time=(?P<val>[0-9.]+) ms",
		Multiplier: 1000000,
		Timeout:    5 * time.Second,
	}

	ctx, cancel := context.WithTimeout(context.Background(), cfg.Timeout)
	defer cancel()

	_, err := runCommand(ctx, cfg)
	if err == nil {
		t.Fatal("expected error for DNS resolution failure, got nil")
	}
	if strings.Contains(err.Error(), "probe timed out") {
		t.Errorf("unexpected timeout classification for non-timeout failure: %q", err.Error())
	}
	if !strings.Contains(err.Error(), "command failed") {
		t.Errorf("expected error to contain %q, got %q", "command failed", err.Error())
	}
}

func TestRunCommand_ContextDeadlineExceeded(t *testing.T) {
	cfg := Config{
		Type:       "ping",
		Command:    "sh",
		Args:       []string{"-c", "exec sleep 2"},
		Pattern:    "time=(?P<val>[0-9.]+) ms",
		Multiplier: 1000000,
		Timeout:    50 * time.Millisecond,
	}

	ctx, cancel := context.WithTimeout(context.Background(), cfg.Timeout)
	defer cancel()

	_, err := runCommand(ctx, cfg)
	if err == nil {
		t.Fatal("expected timeout error, got nil")
	}
	if !strings.Contains(err.Error(), "probe timed out after") {
		t.Errorf("expected error to contain %q, got %q", "probe timed out after", err.Error())
	}
}

func TestRunCommand_PingSuccess(t *testing.T) {
	cfg := Config{
		Type:       "ping",
		Command:    "sh",
		Args:       []string{"-c", `printf '64 bytes from 1.1.1.1: icmp_seq=1 ttl=57 time=12.5 ms\n'`},
		Pattern:    "time=(?P<val>[0-9.]+) ms",
		Multiplier: 1000000,
		Timeout:    5 * time.Second,
	}

	ctx, cancel := context.WithTimeout(context.Background(), cfg.Timeout)
	defer cancel()

	val, err := runCommand(ctx, cfg)
	if err != nil {
		t.Fatalf("runCommand() error = %v", err)
	}
	want := 12.5 * 1000000
	if val != want {
		t.Errorf("runCommand() = %v, want %v", val, want)
	}
}
