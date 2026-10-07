package valuedomain

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/caddyserver/caddy/v2"
	"github.com/caddyserver/caddy/v2/caddyconfig/caddyfile"
	"github.com/libdns/libdns"
)

type mockAPI struct {
	mu           sync.Mutex
	records      string
	ttl          int64
	nsType       string
	gets, puts   int
	failAfterPut bool
}

func mockProvider(t *testing.T, initial string) (*Provider, *mockAPI) {
	t.Helper()
	m := &mockAPI{records: initial, ttl: 1200, nsType: "valuedomain1"}
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		m.mu.Lock()
		defer m.mu.Unlock()
		if r.URL.Path != "/domains/example.com/dns" || r.Header.Get("Authorization") != "Bearer test-secret" {
			t.Error("wrong path or authorization")
			w.WriteHeader(400)
			return
		}
		switch r.Method {
		case "GET":
			m.gets++
		case "PUT":
			if r.Header.Get("Content-Type") != "application/json" {
				t.Error("missing content type")
			}
			var incoming dnsSettings
			if json.NewDecoder(r.Body).Decode(&incoming) != nil || incoming.Records == nil || incoming.TTL == nil {
				t.Error("invalid update body")
				w.WriteHeader(400)
				return
			}
			if *incoming.TTL != m.ttl || incoming.NSType != m.nsType {
				t.Error("TTL/ns_type changed")
			}
			m.records = *incoming.Records
			m.puts++
			if m.failAfterPut {
				m.failAfterPut = false
				w.WriteHeader(503)
				fmt.Fprint(w, "test-secret")
				return
			}
		default:
			t.Errorf("unexpected method: %s", r.Method)
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"results": dnsSettings{NSType: m.nsType, Records: &m.records, TTL: &m.ttl}})
	}))
	t.Cleanup(s.Close)
	return &Provider{APIToken: "test-secret", endpoint: s.URL, client: s.Client()}, m
}

func challenge(value string) libdns.Record {
	return libdns.TXT{Name: "_acme-challenge", Text: value, TTL: time.Minute}
}

func TestPreservationAndIdempotency(t *testing.T) {
	initial := "# untouched\r\na @ 192.0.2.1\r\nmx @ 10\r\ntxt @ v=spf1 mx ~all\r\nunknown keep arbitrary data\r\ntxt _acme-challenge keep-me\r\n"
	p, m := mockProvider(t, initial)
	ctx := context.Background()
	records := []libdns.Record{challenge("token-A"), libdns.RR{Type: "TXT", Name: "_acme-challenge", Data: "token-B"}}
	for range 2 {
		got, err := p.AppendRecords(ctx, "EXAMPLE.COM.", records)
		if err != nil || len(got) != 2 {
			t.Fatalf("append: %v, %v", got, err)
		}
		if got[0].RR().TTL != 1200*time.Second {
			t.Fatal("returned TTL must reflect zone TTL")
		}
	}
	if m.puts != 1 || !strings.HasPrefix(m.records, initial) {
		t.Fatal("retry modified existing data")
	}
	for range 2 {
		if _, err := p.DeleteRecords(ctx, "example.com", records[:1]); err != nil {
			t.Fatal(err)
		}
	}
	if m.puts != 2 || containsTXT(m.records, challenge("token-A").(libdns.TXT)) || !containsTXT(m.records, challenge("token-B").(libdns.TXT)) {
		t.Fatal("deletion did not preserve the other TXT value")
	}
	if _, err := p.DeleteRecords(ctx, "example.com.", records[1:]); err != nil {
		t.Fatal(err)
	}
	if m.records != initial || m.gets != 5 {
		t.Fatalf("existing DNS not preserved or not fetched each time: %q / %d", m.records, m.gets)
	}
}

func TestParallelProviderInstances(t *testing.T) {
	initial := "a @ 192.0.2.1\n"
	p, m := mockProvider(t, initial)
	const count = 24
	var wg sync.WaitGroup
	for i := range count {
		wg.Go(func() {
			other := &Provider{APIToken: p.APIToken, endpoint: p.endpoint, client: p.client}
			if _, err := other.AppendRecords(context.Background(), "EXAMPLE.COM.", []libdns.Record{challenge(fmt.Sprintf("token-%d", i))}); err != nil {
				t.Error(err)
			}
		})
	}
	wg.Wait()
	for i := range count {
		if !containsTXT(m.records, challenge(fmt.Sprintf("token-%d", i)).(libdns.TXT)) {
			t.Fatal("parallel append lost a value")
		}
	}
	for i := range count / 2 {
		wg.Go(func() {
			other := &Provider{APIToken: p.APIToken, endpoint: p.endpoint, client: p.client}
			if _, err := other.DeleteRecords(context.Background(), "example.com", []libdns.Record{challenge(fmt.Sprintf("token-%d", i))}); err != nil {
				t.Error(err)
			}
		})
	}
	wg.Wait()
	for i := range count {
		if containsTXT(m.records, challenge(fmt.Sprintf("token-%d", i)).(libdns.TXT)) != (i >= count/2) {
			t.Fatal("parallel deletion lost another value")
		}
	}
	if !strings.HasPrefix(m.records, initial) {
		t.Fatal("parallel operations changed existing DNS")
	}
}

func TestRetryAfterAmbiguousWrite(t *testing.T) {
	p, m := mockProvider(t, "a @ 192.0.2.1\n")
	m.failAfterPut = true
	_, err := p.AppendRecords(context.Background(), "example.com.", []libdns.Record{challenge("token-A")})
	if err == nil || strings.Contains(err.Error(), "test-secret") {
		t.Fatal("missing or unsafe error")
	}
	// A separate writer made a change after the failed response.
	m.mu.Lock()
	m.records += "txt other keep-this\n"
	m.mu.Unlock()
	got, err := p.AppendRecords(context.Background(), "example.com.", []libdns.Record{challenge("token-A")})
	if err != nil || len(got) != 1 || m.puts != 1 || !strings.Contains(m.records, "txt other keep-this") {
		t.Fatal("retry used stale data or failed to return the existing record")
	}
	m.failAfterPut = true
	if _, err := p.DeleteRecords(context.Background(), "example.com.", got); err == nil {
		t.Fatal("missing delete error")
	}
	deleted, err := p.DeleteRecords(context.Background(), "example.com.", got)
	if err != nil || len(deleted) != 0 || m.puts != 2 {
		t.Fatal("delete retry was not idempotent")
	}
}

func TestZoneVariantsAndExactValueDeletion(t *testing.T) {
	for _, initial := range []string{"", "a @ 192.0.2.1", "a @ 192.0.2.1\n"} {
		p, m := mockProvider(t, initial)
		m.nsType = "valuedomain11"
		record := libdns.TXT{Name: "_acme-challenge.sub", Text: "token"}
		got, err := p.AppendRecords(context.Background(), "example.com.", []libdns.Record{record, record})
		if err != nil || len(got) != 2 || strings.Count(m.records, "txt _acme-challenge.sub token\n") != 1 || !strings.HasPrefix(m.records, initial) {
			t.Fatalf("append blank/no-newline/duplicate: %v", err)
		}
		if _, err := p.DeleteRecords(context.Background(), "example.com.", []libdns.Record{record}); err != nil {
			t.Fatal(err)
		}
		if strings.TrimSuffix(m.records, "\n") != strings.TrimSuffix(initial, "\n") {
			t.Fatal("original record content changed")
		}
	}
	initial := "  TXT\t_ACME-CHALLENGE token\r\n" +
		"txt _acme-challenge token-extra\n" +
		"txt _acme-challenge.sub token\n" +
		"txt _acme-challenge keep-me\n"
	p, m := mockProvider(t, initial)
	if _, err := p.DeleteRecords(context.Background(), "example.com.", []libdns.Record{challenge("token")}); err != nil {
		t.Fatal(err)
	}
	if m.records != strings.SplitN(initial, "\r\n", 2)[1] {
		t.Fatal("name/value deletion was not exact")
	}
}

func TestReadFailureDoesNotWriteOrExposeSecret(t *testing.T) {
	for _, status := range []int{401, 403, 404, 429, 500, 503} {
		s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Method != "GET" {
				t.Error("must not PUT after read failure")
			}
			w.WriteHeader(status)
			fmt.Fprint(w, "test-secret")
		}))
		p := Provider{APIToken: "test-secret", endpoint: s.URL, client: s.Client()}
		_, err := p.AppendRecords(context.Background(), "example.com.", []libdns.Record{challenge("token")})
		s.Close()
		if err == nil || strings.Contains(err.Error(), "test-secret") {
			t.Fatal("missing or unsafe read error")
		}
	}
}

func TestRejectIncompleteOrUnsupportedSettings(t *testing.T) {
	for _, body := range []string{
		`{}`, `{"results":null}`, `{"results":{"ns_type":"valuedomain1","records":""}}`,
		`{"results":{"ns_type":"valuedomain1","ttl":1200}}`,
		`{"results":{"ns_type":"gmo","records":"a @ 192.0.2.1","ttl":1200}}`,
		`{"results":{"ns_type":"valuedomain1","records":"","ttl":-1}}`,
		`{"results":{"ns_type":"valuedomain1","records":null,"ttl":1200}}`, `not-json`,
	} {
		t.Run(body, func(t *testing.T) {
			s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Method != "GET" {
					t.Error("must not PUT unsafe settings")
				}
				fmt.Fprint(w, body)
			}))
			defer s.Close()
			p := Provider{APIToken: "test-secret", endpoint: s.URL, client: s.Client()}
			if _, err := p.AppendRecords(context.Background(), "example.com", []libdns.Record{challenge("token")}); err == nil {
				t.Fatal("unsafe response accepted")
			}
		})
	}
}

func TestRejectInvalidInputsBeforeAPI(t *testing.T) {
	p, m := mockProvider(t, "")
	for _, rec := range []libdns.Record{
		libdns.RR{Type: "A", Name: "_acme-challenge", Data: "192.0.2.1"},
		libdns.TXT{Name: "@", Text: "token"}, libdns.TXT{Name: "_acme-challenge.", Text: "token"},
		libdns.TXT{Name: "_acme-challenge", Text: "token\ntxt @ injected"},
		libdns.TXT{Name: "_acme-challenge", Text: "\"token\""}, nil,
	} {
		if _, err := p.AppendRecords(context.Background(), "example.com", []libdns.Record{rec}); err == nil {
			t.Fatal("invalid record accepted")
		}
	}
	if _, err := p.DeleteRecords(context.Background(), "../example.com", []libdns.Record{challenge("token")}); err == nil {
		t.Fatal("invalid zone accepted")
	}
	if m.gets != 0 || m.puts != 0 {
		t.Fatal("invalid request reached API")
	}
}

func TestCancelledLockWait(t *testing.T) {
	p, m := mockProvider(t, "")
	gate, _ := zoneLocks.LoadOrStore("example.com", make(chan struct{}, 1))
	gate.(chan struct{}) <- struct{}{}
	defer func() { <-gate.(chan struct{}) }()
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer cancel()
	_, err := p.AppendRecords(ctx, "example.com", []libdns.Record{challenge("token")})
	if !errors.Is(err, context.DeadlineExceeded) || m.gets != 0 {
		t.Fatalf("cancelled wait: %v", err)
	}
}

func TestAPIDeadline(t *testing.T) {
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { <-r.Context().Done() }))
	defer s.Close()
	p := Provider{APIToken: "test-secret", endpoint: s.URL, client: s.Client()}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer cancel()
	_, err := p.AppendRecords(ctx, "example.com", []libdns.Record{challenge("token")})
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("API ignored deadline: %v", err)
	}
}

func TestRedirectDoesNotForwardCredentials(t *testing.T) {
	received := false
	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { received = true }))
	defer target.Close()
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { http.Redirect(w, r, target.URL, 302) }))
	defer s.Close()
	p := Provider{APIToken: "test-secret", endpoint: s.URL}
	_, err := p.AppendRecords(context.Background(), "example.com", []libdns.Record{challenge("token")})
	if err == nil || received {
		t.Fatal("redirect forwarded credentials")
	}
}

func TestCaddyfileAndEnvironment(t *testing.T) {
	t.Setenv("VALUE_DOMAIN_API_TOKEN", "test-secret")
	for _, config := range []string{"valuedomain", "valuedomain {env.VALUE_DOMAIN_API_TOKEN}", "valuedomain {\n api_token {env.VALUE_DOMAIN_API_TOKEN}\n}"} {
		var p Provider
		if err := p.UnmarshalCaddyfile(caddyfile.NewTestDispenser(config)); err != nil {
			t.Fatal(err)
		}
		if err := p.Provision(caddy.Context{}); err != nil {
			t.Fatal(err)
		}
		if p.token != "test-secret" {
			t.Fatal("environment token not resolved")
		}
		encoded, _ := json.Marshal(p)
		if strings.Contains(string(encoded), "test-secret") {
			t.Fatal("resolved secret serialized")
		}
	}
	for _, config := range []string{"valuedomain a test-secret", "valuedomain {\n unknown test-secret\n}", "valuedomain {\n api_token a\n api_token test-secret\n}", "valuedomain {\n api_token a test-secret\n}"} {
		var p Provider
		err := p.UnmarshalCaddyfile(caddyfile.NewTestDispenser(config))
		if err == nil {
			t.Fatal("invalid Caddyfile accepted")
		}
		if strings.Contains(err.Error(), "test-secret") {
			t.Fatal("parse error exposed secret")
		}
	}
	t.Setenv("VALUE_DOMAIN_API_TOKEN", "")
	if err := (&Provider{}).Provision(caddy.Context{}); err == nil {
		t.Fatal("empty token accepted")
	}
}

func TestQuotedAPIValues(t *testing.T) {
	initial := "a @ 192.0.2.1\ntxt _acme-challenge \"keep-me\"\n"
	p, m := mockProvider(t, initial+"txt _acme-challenge \"token-A\"\n"+"txt _acme-challenge \"token-B\"\n")
	ctx := context.Background()
	for range 2 {
		got, err := p.AppendRecords(ctx, "example.com", []libdns.Record{challenge("token-A")})
		if err != nil || len(got) != 1 || m.puts != 0 {
			t.Fatalf("quoted retry: %v", err)
		}
	}
	for range 2 {
		if _, err := p.DeleteRecords(ctx, "example.com", []libdns.Record{challenge("token-A")}); err != nil {
			t.Fatal(err)
		}
	}
	if m.records != initial+"txt _acme-challenge \"token-B\"\n" || m.puts != 1 {
		t.Fatal("quoted delete lost another value or was not idempotent")
	}
	for _, value := range []string{`"token-B-extra"`, `"token-B" "other"`, `"token-B`, `token-B"`} {
		if matchesTXT("txt _acme-challenge "+value, challenge("token-B").(libdns.TXT)) {
			t.Fatal("partial or malformed value matched")
		}
	}
}
