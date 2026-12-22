package cloudflare

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"strconv"
	"strings"
)

// DNSRecord is one Cloudflare DNS record. Only the fields the panel shows and edits are
// decoded; other fields of the API response are ignored.
type DNSRecord struct {
	ID         string `json:"id,omitempty"`
	Type       string `json:"type"`
	Name       string `json:"name"`
	Content    string `json:"content"`
	TTL        int    `json:"ttl"`
	Proxied    bool   `json:"proxied"`
	ModifiedOn string `json:"modified_on,omitempty"`
}

// DNSRecordInput is the body for creating a DNS record.
type DNSRecordInput struct {
	Type    string
	Name    string
	Content string
	TTL     int
	Proxied bool
}

func validRecordID(id string) bool {
	if id == "" || len(id) > 64 {
		return false
	}
	for _, r := range id {
		if !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '_' || r == '-') {
			return false
		}
	}
	return true
}

func recordOpError(err error) error {
	if err == nil {
		return nil
	}
	var ce *Error
	if errors.As(err, &ce) && ce.Code == CodeZoneMissing {
		// A record-scoped 404 means the record vanished between reading and writing.
		return &Error{Code: CodeDNSRecordMissing, Detail: ce.Detail}
	}
	return err
}

// normalizeRecordHost accepts a normal host name or a wildcard name such as *.example.com.
func normalizeRecordHost(host string) (string, bool) {
	h := strings.ToLower(strings.TrimSpace(host))
	h = strings.TrimSuffix(h, ".")
	if strings.HasPrefix(h, "*.") {
		rest, ok := NormalizeHost(strings.TrimPrefix(h, "*."))
		if !ok {
			return "", false
		}
		return "*." + rest, true
	}
	return NormalizeHost(host)
}

// ListDNSRecords returns all records at exactly host in the zone (paginated). The API's name
// filter is exact in Cloudflare, and the result is filtered again client-side. Wildcard
// record names (*.example.com) are accepted.
func (c *Client) ListDNSRecords(ctx context.Context, token, zoneID, host string) ([]DNSRecord, error) {
	h, ok := normalizeRecordHost(host)
	if !ok {
		return nil, &Error{Code: CodeInvalidHost, Detail: SanitizeError("invalid host "+host, token)}
	}
	out := []DNSRecord{}
	for page := 1; page <= 100; page++ {
		q := url.Values{"name": {h}, "per_page": {"100"}, "page": {strconv.Itoa(page)}}
		var records []DNSRecord
		info, err := c.do(ctx, http.MethodGet, "/zones/"+url.PathEscape(zoneID)+"/dns_records", q, nil, token, "dns_read", &records)
		if err != nil {
			return nil, err
		}
		for _, r := range records {
			if strings.EqualFold(strings.TrimSuffix(r.Name, "."), h) {
				r.Type = strings.ToUpper(r.Type)
				out = append(out, r)
			}
		}
		if info == nil || info.TotalPages <= page || len(records) == 0 {
			break
		}
	}
	return out, nil
}

// CreateDNSRecord creates one record and returns what Cloudflare stored.
func (c *Client) CreateDNSRecord(ctx context.Context, token, zoneID string, in DNSRecordInput) (DNSRecord, error) {
	var out DNSRecord
	name, ok := NormalizeHost(in.Name)
	if !ok {
		return out, &Error{Code: CodeInvalidHost, Detail: SanitizeError("invalid host "+in.Name, token)}
	}
	typ := strings.ToUpper(strings.TrimSpace(in.Type))
	if typ != "A" && typ != "AAAA" && typ != "CNAME" {
		return out, &Error{Code: CodeAPI, Detail: "unsupported DNS record type"}
	}
	content := strings.TrimSpace(in.Content)
	if content == "" || strings.ContainsAny(content, "\r\n\x00") {
		return out, &Error{Code: CodeAPI, Detail: "invalid DNS record content"}
	}
	ttl := in.TTL
	if ttl == 0 {
		ttl = 1
	}
	body := map[string]any{"type": typ, "name": name, "content": content, "ttl": ttl, "proxied": in.Proxied}
	if _, err := c.do(ctx, http.MethodPost, "/zones/"+url.PathEscape(zoneID)+"/dns_records", nil, body, token, "dns_write", &out); err != nil {
		return DNSRecord{}, recordOpError(err)
	}
	return out, nil
}

// UpdateDNSRecordContent changes only the content of an existing record (PATCH), leaving
// its type, TTL, proxy flag and any other fields untouched.
func (c *Client) UpdateDNSRecordContent(ctx context.Context, token, zoneID, recordID, content string) (DNSRecord, error) {
	var out DNSRecord
	if !validRecordID(recordID) {
		return out, &Error{Code: CodeAPI, Detail: "invalid record id"}
	}
	content = strings.TrimSpace(content)
	if content == "" || strings.ContainsAny(content, "\r\n\x00") {
		return out, &Error{Code: CodeAPI, Detail: "invalid DNS record content"}
	}
	body := map[string]any{"content": content}
	if _, err := c.do(ctx, http.MethodPatch, "/zones/"+url.PathEscape(zoneID)+"/dns_records/"+url.PathEscape(recordID), nil, body, token, "dns_write", &out); err != nil {
		return DNSRecord{}, recordOpError(err)
	}
	return out, nil
}

// DeleteDNSRecord deletes exactly one record by id.
func (c *Client) DeleteDNSRecord(ctx context.Context, token, zoneID, recordID string) error {
	if !validRecordID(recordID) {
		return &Error{Code: CodeAPI, Detail: "invalid record id"}
	}
	_, err := c.do(ctx, http.MethodDelete, "/zones/"+url.PathEscape(zoneID)+"/dns_records/"+url.PathEscape(recordID), nil, nil, token, "dns_write", nil)
	return recordOpError(err)
}
