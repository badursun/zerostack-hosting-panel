package cloudflare

import (
	"context"
	"net/http"
	"net/url"
)

// Origin certificate error codes.
const (
	CodeCertNoProxy    = "cloudflare.origin_cert_no_proxy"
	CodeCertNotProxied = "cloudflare.origin_cert_not_proxied"
	CodeCertNotServed  = "cloudflare.origin_cert_not_served"
	CodeCertInvalid    = "cloudflare.origin_cert_invalid"
	CodeCertNotFound   = "cloudflare.origin_cert_not_found"
)

// OriginCertificate is a certificate issued by Cloudflare's Origin CA. Only Cloudflare trusts it.
type OriginCertificate struct {
	ID          string `json:"id"`
	Certificate string `json:"certificate"`
}

// CreateOriginCertificate asks Origin CA to sign csr (PEM, ECDSA) for the hostnames. The private
// key stays with the caller. days must be one of the validities Cloudflare offers.
func (c *Client) CreateOriginCertificate(ctx context.Context, token, csr string, hostnames []string, days int) (OriginCertificate, error) {
	var out OriginCertificate
	body := map[string]any{"csr": csr, "hostnames": hostnames, "request_type": "origin-ecc", "requested_validity": days}
	if _, err := c.do(ctx, http.MethodPost, "/certificates", nil, body, token, "ssl_edit", &out); err != nil {
		return out, err
	}
	if out.ID == "" || out.Certificate == "" {
		return out, &Error{Code: CodeAPI, Detail: "no certificate in the answer"}
	}
	return out, nil
}

// RevokeOriginCertificate revokes a certificate for good. One that is already gone is not an error.
func (c *Client) RevokeOriginCertificate(ctx context.Context, token, id string) error {
	_, err := c.do(ctx, http.MethodDelete, "/certificates/"+url.PathEscape(id), nil, nil, token, "ssl_edit", nil)
	if CodeOf(err) == CodeZoneMissing { // 404
		return nil
	}
	return err
}
