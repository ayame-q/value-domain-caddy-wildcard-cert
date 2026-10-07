package valuedomain

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/libdns/libdns"
)

const apiEndpoint = "https://api-one.value-domain.com/v2"
const operationTimeout = 30 * time.Second
const maxResponseBytes = 4 << 20

type doer interface {
	Do(*http.Request) (*http.Response, error)
}

// Never forward credentials via redirects, even to another official endpoint.
var apiClient = &http.Client{
	Timeout:       operationTimeout,
	CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
}

// Shared by all provider instances (including overlapping Caddy reloads).
// Entries live for the process lifetime: only configured zones create entries.
var zoneLocks sync.Map

var domainPattern = regexp.MustCompile(`^[a-z0-9](?:[a-z0-9-]{0,61}[a-z0-9])?(?:\.[a-z0-9](?:[a-z0-9-]{0,61}[a-z0-9])?)*$`)
var challengePattern = regexp.MustCompile(`^_acme-challenge(?:\.[a-z0-9](?:[a-z0-9-]{0,61}[a-z0-9])?)*$`)
var valuePattern = regexp.MustCompile(`^[A-Za-z0-9_-]{1,255}$`)

type dnsSettings struct {
	NSType  string  `json:"ns_type"`
	Records *string `json:"records"`
	TTL     *int64  `json:"ttl"`
}

func (p *Provider) change(ctx context.Context, zone string, records []libdns.Record, deleting bool) ([]libdns.Record, error) {
	zone = strings.ToLower(strings.TrimSuffix(zone, "."))
	if len(zone) > 253 || !domainPattern.MatchString(zone) {
		return nil, errors.New("valuedomain: invalid zone (use an ASCII/Punycode domain)")
	}
	wanted := make([]libdns.TXT, 0, len(records))
	for _, record := range records {
		if record == nil {
			return nil, errors.New("valuedomain: nil record")
		}
		rr := record.RR()
		name := strings.ToLower(rr.Name)
		if rr.Type != "TXT" || !challengePattern.MatchString(name) || len(name)+len(zone)+1 > 253 || !valuePattern.MatchString(rr.Data) {
			return nil, errors.New("valuedomain: only relative _acme-challenge TXT names and unquoted base64url values are supported")
		}
		wanted = append(wanted, libdns.TXT{Name: name, Text: rr.Data})
	}
	if len(wanted) == 0 {
		return nil, nil
	}
	token, err := p.apiToken()
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(ctx, operationTimeout)
	defer cancel()
	lock, _ := zoneLocks.LoadOrStore(zone, make(chan struct{}, 1))
	gate := lock.(chan struct{})
	select {
	case gate <- struct{}{}:
		defer func() { <-gate }()
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	var response struct {
		Results *dnsSettings `json:"results"`
	}
	path := "/domains/" + zone + "/dns"
	if err := p.request(ctx, token, http.MethodGet, path, nil, &response); err != nil {
		return nil, err
	}
	settings := response.Results
	if settings == nil || settings.Records == nil || settings.TTL == nil || *settings.TTL < 0 || *settings.TTL > int64((1<<63-1)/int64(time.Second)) {
		return nil, errors.New("valuedomain: incomplete or invalid DNS settings; refusing to replace zone")
	}
	if settings.NSType != "valuedomain1" && settings.NSType != "valuedomain11" {
		return nil, errors.New("valuedomain: DNS requires ns_type valuedomain1 or valuedomain11")
	}
	original := *settings.Records
	updated := original
	var changed []libdns.Record
	for _, txt := range wanted {
		txt.TTL = time.Duration(*settings.TTL) * time.Second
		if deleting {
			var removed bool
			updated, removed = removeTXT(updated, txt)
			if removed {
				changed = append(changed, txt)
			}
		} else if !containsTXT(updated, txt) {
			if updated != "" && !strings.HasSuffix(updated, "\n") {
				updated += "\n"
			}
			updated += "txt " + txt.Name + " " + txt.Text + "\n"
		}
		// CertMagic requires one returned record for every successful Present,
		// including a retry after a PUT whose response was lost.
		if !deleting {
			changed = append(changed, txt)
		}
	}
	if updated == original {
		return changed, nil
	}
	settings.Records = &updated
	// Do not retry this snapshot on an ambiguous PUT failure. The next operation
	// must GET again before writing; the server may already have applied it.
	if err := p.request(ctx, token, http.MethodPut, path, settings, nil); err != nil {
		return nil, err
	}
	return changed, nil
}

// Preserve every untouched line byte-for-byte, including unknown record types,
// comments, whitespace and CRLF. Only the documented "txt name value" form is
// interpreted. The API may wrap an ACME value in double quotes on read.
func matchesTXT(line string, txt libdns.TXT) bool {
	line = strings.TrimSpace(line)
	kind, rest, ok := cutField(line)
	if !ok || !strings.EqualFold(kind, "txt") {
		return false
	}
	name, value, ok := cutField(rest)
	value = strings.TrimSpace(value)
	return ok && strings.EqualFold(name, txt.Name) && (value == txt.Text || value == `"`+txt.Text+`"`)
}

func cutField(s string) (string, string, bool) {
	i := strings.IndexAny(s, " \t")
	if i < 0 {
		return "", "", false
	}
	return s[:i], strings.TrimLeft(s[i:], " \t"), true
}

func containsTXT(records string, txt libdns.TXT) bool {
	for _, line := range strings.SplitAfter(records, "\n") {
		if matchesTXT(line, txt) {
			return true
		}
	}
	return false
}

func removeTXT(records string, txt libdns.TXT) (string, bool) {
	var b strings.Builder
	removed := false
	for _, line := range strings.SplitAfter(records, "\n") {
		if matchesTXT(line, txt) {
			removed = true
		} else {
			b.WriteString(line)
		}
	}
	return b.String(), removed
}

func (p *Provider) request(ctx context.Context, token, method, path string, payload, result any) error {
	var body io.Reader
	if payload != nil {
		encoded, err := json.Marshal(payload)
		if err != nil {
			return errors.New("valuedomain: cannot encode DNS settings")
		}
		body = bytes.NewReader(encoded)
	}
	endpoint := p.endpoint
	if endpoint == "" {
		endpoint = apiEndpoint
	}
	req, err := http.NewRequestWithContext(ctx, method, endpoint+path, body)
	if err != nil {
		return errors.New("valuedomain: cannot create API request")
	}
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Accept", "application/json")
	if payload != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	client := p.client
	if client == nil {
		client = apiClient
	}
	resp, err := client.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		return errors.New("valuedomain: API transport failed; server state may be unknown")
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		// API error bodies may echo credentials or records. Never log/return them.
		return fmt.Errorf("valuedomain: API %s failed (HTTP %d)", method, resp.StatusCode)
	}
	if result != nil {
		data, err := io.ReadAll(io.LimitReader(resp.Body, maxResponseBytes+1))
		if err != nil || len(data) > maxResponseBytes || json.Unmarshal(data, result) != nil {
			return errors.New("valuedomain: invalid API response; refusing to replace zone")
		}
	}
	return nil
}
