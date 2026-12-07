package cloudflare

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"
)

type mockRoundTrip func(*http.Request) (*http.Response, error)

func (f mockRoundTrip) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func jsonResp(status int, payload any) *http.Response {
	b, _ := json.Marshal(payload)
	return &http.Response{
		StatusCode: status,
		Body:       io.NopCloser(bytes.NewReader(b)),
		Header:     http.Header{"Content-Type": []string{"application/json"}},
	}
}

func TestDeleteTunnelDNSRecordsOnlyRemovesMatchingTunnelCNAME(t *testing.T) {
	const tunnelID = "11111111-2222-3333-4444-555555555555"
	deletedIDs := make([]string, 0)

	cf := NewClient("test-token")
	cf.SetHTTPClient(&http.Client{
		Transport: mockRoundTrip(func(r *http.Request) (*http.Response, error) {
			switch {
			case r.Method == http.MethodGet && strings.HasPrefix(r.URL.Path, "/client/v4/zones") && !strings.Contains(r.URL.Path, "dns_records"):
				return jsonResp(200, map[string]any{
					"success": true,
					"result": []map[string]any{
						{"id": "z1", "name": "example.com", "status": "active"},
					},
				}), nil
			case r.Method == http.MethodGet && r.URL.Path == "/client/v4/zones/z1/dns_records":
				return jsonResp(200, map[string]any{
					"success": true,
					"result": []map[string]any{
						{"id": "rec-match", "type": "CNAME", "name": "app.example.com", "content": tunnelID + ".cfargotunnel.com"},
						{"id": "rec-other-tunnel", "type": "CNAME", "name": "other.example.com", "content": "aaaaaaaa-bbbb-cccc-dddd-eeeeeeeeeeee.cfargotunnel.com"},
						{"id": "rec-normal", "type": "CNAME", "name": "www.example.com", "content": "cdn.example.net"},
					},
				}), nil
			case r.Method == http.MethodDelete && strings.HasPrefix(r.URL.Path, "/client/v4/zones/z1/dns_records/"):
				parts := strings.Split(r.URL.Path, "/")
				deletedIDs = append(deletedIDs, parts[len(parts)-1])
				return jsonResp(200, map[string]any{"success": true, "result": map[string]any{"id": parts[len(parts)-1]}}), nil
			default:
				t.Fatalf("unexpected request: %s %s", r.Method, r.URL.String())
				return nil, nil
			}
		}),
	})

	results := cf.DeleteTunnelDNSRecords(context.Background(), tunnelID)
	if len(deletedIDs) != 1 || deletedIDs[0] != "rec-match" {
		t.Fatalf("expected only rec-match deleted, got %v", deletedIDs)
	}
	if len(results) != 1 || results[0].Action != "deleted" || results[0].Hostname != "app.example.com" {
		t.Fatalf("unexpected cleanup results: %+v", results)
	}
}
