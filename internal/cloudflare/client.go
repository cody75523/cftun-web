package cloudflare

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
)

const DefaultBaseURL = "https://api.cloudflare.com/client/v4"

type Client struct {
	token   string
	baseURL string
	http    *http.Client
}

func NewClient(apiToken string) *Client {
	return &Client{
		token:   strings.TrimSpace(apiToken),
		baseURL: DefaultBaseURL,
		http: &http.Client{
			Timeout: 20 * time.Second,
		},
	}
}

func (c *Client) SetBaseURL(u string) {
	c.baseURL = strings.TrimRight(u, "/")
}

func (c *Client) SetHTTPClient(hc *http.Client) {
	if hc != nil {
		c.http = hc
	}
}

type apiError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

type apiResponse[T any] struct {
	Success  bool       `json:"success"`
	Errors   []apiError `json:"errors"`
	Messages []apiError `json:"messages"`
	Result   T          `json:"result"`
}

func (c *Client) do(ctx context.Context, method, path string, body any, out any) error {
	if c.token == "" {
		return errors.New("未配置 Cloudflare API Token")
	}

	var reqBody io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			return err
		}
		reqBody = bytes.NewReader(b)
	}

	req, err := http.NewRequestWithContext(ctx, method, c.baseURL+path, reqBody)
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+c.token)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json")

	resp, err := c.http.Do(req)
	if err != nil {
		return fmt.Errorf("请求 Cloudflare API 失败: %w", err)
	}
	defer resp.Body.Close()

	raw, err := io.ReadAll(io.LimitReader(resp.Body, 10<<20))
	if err != nil {
		return err
	}

	var envelope struct {
		Success bool            `json:"success"`
		Errors  []apiError      `json:"errors"`
		Result  json.RawMessage `json:"result"`
	}
	if err := json.Unmarshal(raw, &envelope); err != nil {
		return fmt.Errorf("Cloudflare API 返回异常 (HTTP %d): %s", resp.StatusCode, string(raw))
	}
	if !envelope.Success || resp.StatusCode >= 400 {
		if len(envelope.Errors) > 0 {
			msgs := make([]string, 0, len(envelope.Errors))
			for _, e := range envelope.Errors {
				msgs = append(msgs, fmt.Sprintf("[%d] %s", e.Code, e.Message))
			}
			return errors.New("Cloudflare API 错误: " + strings.Join(msgs, "; "))
		}
		return fmt.Errorf("Cloudflare API 请求失败 (HTTP %d)", resp.StatusCode)
	}

	if out != nil && len(envelope.Result) > 0 && string(envelope.Result) != "null" {
		if err := json.Unmarshal(envelope.Result, out); err != nil {
			return fmt.Errorf("解析 Cloudflare 响应失败: %w", err)
		}
	}
	return nil
}

// --- Token & Account ---

type TokenVerifyResult struct {
	ID        string `json:"id"`
	Status    string `json:"status"`
	NotBefore string `json:"not_before,omitempty"`
	ExpiresOn string `json:"expires_on,omitempty"`
}

func (c *Client) VerifyToken(ctx context.Context) (*TokenVerifyResult, error) {
	var res TokenVerifyResult
	if err := c.do(ctx, http.MethodGet, "/user/tokens/verify", nil, &res); err != nil {
		return nil, err
	}
	return &res, nil
}

type Account struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	Type string `json:"type,omitempty"`
}

func (c *Client) ListAccounts(ctx context.Context) ([]Account, error) {
	var res []Account
	if err := c.do(ctx, http.MethodGet, "/accounts?per_page=50", nil, &res); err != nil {
		return nil, err
	}
	if res == nil {
		res = []Account{}
	}
	return res, nil
}

// DiscoverAccounts tries /accounts first, then falls back to extracting account info from /zones
// (which works even when the API Token lacks Account Settings:Read permission).
func (c *Client) DiscoverAccounts(ctx context.Context) (accounts []Account, source string, warnMsg string) {
	accs, accErr := c.ListAccounts(ctx)
	if accErr == nil && len(accs) > 0 {
		return accs, "accounts", ""
	}

	zones, zoneErr := c.ListZones(ctx)
	if zoneErr == nil && len(zones) > 0 {
		seen := make(map[string]struct{})
		extracted := make([]Account, 0)
		for _, z := range zones {
			if z.Account.ID == "" {
				continue
			}
			if _, ok := seen[z.Account.ID]; ok {
				continue
			}
			seen[z.Account.ID] = struct{}{}
			extracted = append(extracted, z.Account)
		}
		if len(extracted) > 0 {
			return extracted, "zones", ""
		}
	}

	var reasons []string
	if accErr != nil {
		reasons = append(reasons, "/accounts: "+accErr.Error())
	} else {
		reasons = append(reasons, "/accounts 返回空列表")
	}
	if zoneErr != nil {
		reasons = append(reasons, "/zones: "+zoneErr.Error())
	} else if len(zones) == 0 {
		reasons = append(reasons, "/zones 未返回任何域名")
	}
	return []Account{}, "", "未能自动获取 Account ID（" + strings.Join(reasons, "；") + "）。请为 Token 添加「Account Settings: Read」或「Zone: Read」权限，或从 Cloudflare 控制台网址 dash.cloudflare.com/<AccountID>/ 中直接复制填写。"
}

// --- Tunnels ---

type TunnelConnection struct {
	ColoName           string `json:"colo_name"`
	ID                 string `json:"id"`
	IsPendingReconnect bool   `json:"is_pending_reconnect"`
	OriginIP           string `json:"origin_ip"`
	OpenedAt           string `json:"opened_at"`
	ClientVersion      string `json:"client_version"`
}

type Tunnel struct {
	ID          string             `json:"id"`
	Name        string             `json:"name"`
	Status      string             `json:"status"` // healthy, degraded, down, inactive
	CreatedAt   string             `json:"created_at"`
	DeletedAt   *string            `json:"deleted_at,omitempty"`
	ConfigSrc   string             `json:"config_src"` // cloudflare or local
	Connections []TunnelConnection `json:"connections"`
	RemoteConfig bool              `json:"remote_config"`
}

func (c *Client) ListTunnels(ctx context.Context, accountID string) ([]Tunnel, error) {
	if accountID == "" {
		return nil, errors.New("请先配置 Account ID")
	}
	var res []Tunnel
	path := fmt.Sprintf("/accounts/%s/cfd_tunnel?is_deleted=false&per_page=100", url.PathEscape(accountID))
	if err := c.do(ctx, http.MethodGet, path, nil, &res); err != nil {
		return nil, err
	}
	if res == nil {
		res = []Tunnel{}
	}
	return res, nil
}

func (c *Client) CreateTunnel(ctx context.Context, accountID, name string) (*Tunnel, error) {
	if accountID == "" {
		return nil, errors.New("请先配置 Account ID")
	}
	name = strings.TrimSpace(name)
	if name == "" {
		return nil, errors.New("Tunnel 名称不能为空")
	}
	payload := map[string]any{
		"name":       name,
		"config_src": "cloudflare",
	}
	var res Tunnel
	path := fmt.Sprintf("/accounts/%s/cfd_tunnel", url.PathEscape(accountID))
	if err := c.do(ctx, http.MethodPost, path, payload, &res); err != nil {
		return nil, err
	}
	return &res, nil
}

func (c *Client) DeleteTunnel(ctx context.Context, accountID, tunnelID string, cleanConnections bool) error {
	if accountID == "" || tunnelID == "" {
		return errors.New("缺少 Account ID 或 Tunnel ID")
	}
	if cleanConnections {
		connPath := fmt.Sprintf("/accounts/%s/cfd_tunnel/%s/connections", url.PathEscape(accountID), url.PathEscape(tunnelID))
		_ = c.do(ctx, http.MethodDelete, connPath, nil, nil)
	}
	path := fmt.Sprintf("/accounts/%s/cfd_tunnel/%s", url.PathEscape(accountID), url.PathEscape(tunnelID))
	return c.do(ctx, http.MethodDelete, path, nil, nil)
}

func (c *Client) GetTunnelToken(ctx context.Context, accountID, tunnelID string) (string, error) {
	if accountID == "" || tunnelID == "" {
		return "", errors.New("缺少 Account ID 或 Tunnel ID")
	}
	var token string
	path := fmt.Sprintf("/accounts/%s/cfd_tunnel/%s/token", url.PathEscape(accountID), url.PathEscape(tunnelID))
	if err := c.do(ctx, http.MethodGet, path, nil, &token); err != nil {
		return "", err
	}
	return token, nil
}

// --- Tunnel Configuration (Ingress / Public Hostname) ---

type OriginRequestConfig struct {
	NoTLSVerify      *bool  `json:"noTLSVerify,omitempty"`
	HTTPHostHeader   string `json:"httpHostHeader,omitempty"`
	OriginServerName string `json:"originServerName,omitempty"`
	ConnectTimeout   int    `json:"connectTimeout,omitempty"`
	HTTP2Origin      *bool  `json:"http2Origin,omitempty"`
}

type IngressRule struct {
	Hostname      string               `json:"hostname,omitempty"`
	Path          string               `json:"path,omitempty"`
	Service       string               `json:"service"`
	OriginRequest *OriginRequestConfig `json:"originRequest,omitempty"`
}

type TunnelConfigDoc struct {
	Ingress []IngressRule `json:"ingress"`
}

type TunnelConfigurationResult struct {
	TunnelID  string          `json:"tunnel_id"`
	Version   int             `json:"version"`
	Source    string          `json:"source"`
	Config    TunnelConfigDoc `json:"config"`
	CreatedAt string          `json:"created_at"`
}

func (c *Client) GetTunnelConfig(ctx context.Context, accountID, tunnelID string) (*TunnelConfigurationResult, error) {
	if accountID == "" || tunnelID == "" {
		return nil, errors.New("缺少 Account ID 或 Tunnel ID")
	}
	var res TunnelConfigurationResult
	path := fmt.Sprintf("/accounts/%s/cfd_tunnel/%s/configurations", url.PathEscape(accountID), url.PathEscape(tunnelID))
	if err := c.do(ctx, http.MethodGet, path, nil, &res); err != nil {
		return nil, err
	}
	if res.Config.Ingress == nil {
		res.Config.Ingress = []IngressRule{}
	}
	return &res, nil
}

func (c *Client) UpdateTunnelConfig(ctx context.Context, accountID, tunnelID string, rules []IngressRule) (*TunnelConfigurationResult, error) {
	if accountID == "" || tunnelID == "" {
		return nil, errors.New("缺少 Account ID 或 Tunnel ID")
	}
	// Ensure a catch-all fallback rule exists at the end (required by Cloudflare)
	cleaned := make([]IngressRule, 0, len(rules)+1)
	var fallback *IngressRule
	for _, r := range rules {
		r.Hostname = strings.TrimSpace(r.Hostname)
		r.Path = strings.TrimSpace(r.Path)
		r.Service = strings.TrimSpace(r.Service)
		if r.Service == "" {
			continue
		}
		if r.Hostname == "" && r.Path == "" {
			rc := r
			fallback = &rc
			continue
		}
		cleaned = append(cleaned, r)
	}
	if fallback != nil {
		cleaned = append(cleaned, *fallback)
	} else {
		cleaned = append(cleaned, IngressRule{Service: "http_status:404"})
	}

	payload := map[string]any{
		"config": TunnelConfigDoc{Ingress: cleaned},
	}
	var res TunnelConfigurationResult
	path := fmt.Sprintf("/accounts/%s/cfd_tunnel/%s/configurations", url.PathEscape(accountID), url.PathEscape(tunnelID))
	if err := c.do(ctx, http.MethodPut, path, payload, &res); err != nil {
		return nil, err
	}
	return &res, nil
}

// --- Zones & DNS Records ---

type Zone struct {
	ID          string   `json:"id"`
	Name        string   `json:"name"`
	Status      string   `json:"status"`
	NameServers []string `json:"name_servers"`
	Account     Account  `json:"account"`
}

func (c *Client) ListZones(ctx context.Context) ([]Zone, error) {
	var res []Zone
	if err := c.do(ctx, http.MethodGet, "/zones?per_page=50&order=name&direction=asc", nil, &res); err != nil {
		return nil, err
	}
	if res == nil {
		res = []Zone{}
	}
	return res, nil
}

type DNSRecord struct {
	ID         string `json:"id"`
	ZoneID     string `json:"zone_id"`
	ZoneName   string `json:"zone_name"`
	Type       string `json:"type"`
	Name       string `json:"name"`
	Content    string `json:"content"`
	Proxied    bool   `json:"proxied"`
	Proxiable  bool   `json:"proxiable"`
	TTL        int    `json:"ttl"`
	Priority   *int   `json:"priority,omitempty"`
	Comment    string `json:"comment,omitempty"`
	CreatedOn  string `json:"created_on,omitempty"`
	ModifiedOn string `json:"modified_on,omitempty"`
}

type DNSRecordInput struct {
	Type     string `json:"type"`
	Name     string `json:"name"`
	Content  string `json:"content"`
	TTL      int    `json:"ttl"`
	Proxied  *bool  `json:"proxied,omitempty"`
	Priority *int   `json:"priority,omitempty"`
	Comment  string `json:"comment,omitempty"`
}

func (c *Client) ListDNSRecords(ctx context.Context, zoneID, search, recordType string) ([]DNSRecord, error) {
	if zoneID == "" {
		return nil, errors.New("缺少 Zone ID")
	}
	q := url.Values{}
	q.Set("per_page", "200")
	q.Set("order", "type")
	if recordType != "" && recordType != "ALL" {
		q.Set("type", recordType)
	}
	if search != "" {
		q.Set("search", search)
	}
	var res []DNSRecord
	path := fmt.Sprintf("/zones/%s/dns_records?%s", url.PathEscape(zoneID), q.Encode())
	if err := c.do(ctx, http.MethodGet, path, nil, &res); err != nil {
		return nil, err
	}
	if res == nil {
		res = []DNSRecord{}
	}
	return res, nil
}

func (c *Client) CreateDNSRecord(ctx context.Context, zoneID string, input DNSRecordInput) (*DNSRecord, error) {
	if zoneID == "" {
		return nil, errors.New("缺少 Zone ID")
	}
	if input.TTL == 0 {
		input.TTL = 1
	}
	var res DNSRecord
	path := fmt.Sprintf("/zones/%s/dns_records", url.PathEscape(zoneID))
	if err := c.do(ctx, http.MethodPost, path, input, &res); err != nil {
		return nil, err
	}
	return &res, nil
}

func (c *Client) UpdateDNSRecord(ctx context.Context, zoneID, recordID string, input DNSRecordInput) (*DNSRecord, error) {
	if zoneID == "" || recordID == "" {
		return nil, errors.New("缺少 Zone ID 或 Record ID")
	}
	if input.TTL == 0 {
		input.TTL = 1
	}
	var res DNSRecord
	path := fmt.Sprintf("/zones/%s/dns_records/%s", url.PathEscape(zoneID), url.PathEscape(recordID))
	if err := c.do(ctx, http.MethodPut, path, input, &res); err != nil {
		return nil, err
	}
	return &res, nil
}

func (c *Client) DeleteDNSRecord(ctx context.Context, zoneID, recordID string) error {
	if zoneID == "" || recordID == "" {
		return errors.New("缺少 Zone ID 或 Record ID")
	}
	path := fmt.Sprintf("/zones/%s/dns_records/%s", url.PathEscape(zoneID), url.PathEscape(recordID))
	return c.do(ctx, http.MethodDelete, path, nil, nil)
}

// SyncResult reports the outcome of syncing or cleaning up a tunnel hostname in Cloudflare DNS.
type SyncResult struct {
	Hostname string `json:"hostname"`
	ZoneName string `json:"zoneName,omitempty"`
	Action   string `json:"action"` // created, updated, deleted, skipped, failed
	Message  string `json:"message"`
}

// SyncTunnelHostnameDNS ensures a proxied CNAME record points hostname -> <tunnelID>.cfargotunnel.com.
func (c *Client) SyncTunnelHostnameDNS(ctx context.Context, hostname, tunnelID string) SyncResult {
	host := strings.ToLower(strings.TrimSuffix(strings.TrimSpace(hostname), "."))
	if host == "" {
		return SyncResult{Hostname: hostname, Action: "skipped", Message: "空主机名"}
	}
	target := fmt.Sprintf("%s.cfargotunnel.com", tunnelID)

	zones, err := c.ListZones(ctx)
	if err != nil {
		return SyncResult{Hostname: host, Action: "failed", Message: "获取域名列表失败: " + err.Error()}
	}

	var matched *Zone
	for i := range zones {
		zn := strings.ToLower(zones[i].Name)
		if host == zn || strings.HasSuffix(host, "."+zn) {
			if matched == nil || len(zn) > len(matched.Name) {
				matched = &zones[i]
			}
		}
	}
	if matched == nil {
		return SyncResult{Hostname: host, Action: "skipped", Message: "未在当前账户下找到匹配的域名 Zone"}
	}

	// Check existing records with exact name
	q := url.Values{}
	q.Set("name", host)
	q.Set("per_page", "20")
	var existing []DNSRecord
	path := fmt.Sprintf("/zones/%s/dns_records?%s", url.PathEscape(matched.ID), q.Encode())
	if err := c.do(ctx, http.MethodGet, path, nil, &existing); err != nil {
		return SyncResult{Hostname: host, ZoneName: matched.Name, Action: "failed", Message: err.Error()}
	}

	proxied := true
	input := DNSRecordInput{
		Type:    "CNAME",
		Name:    host,
		Content: target,
		TTL:     1,
		Proxied: &proxied,
		Comment: "Managed by CF-Panel Tunnel",
	}

	for _, rec := range existing {
		if strings.EqualFold(rec.Name, host) && rec.Type == "CNAME" {
			if strings.EqualFold(rec.Content, target) && rec.Proxied {
				return SyncResult{Hostname: host, ZoneName: matched.Name, Action: "skipped", Message: "DNS CNAME 已指向该隧道"}
			}
			if _, err := c.UpdateDNSRecord(ctx, matched.ID, rec.ID, input); err != nil {
				return SyncResult{Hostname: host, ZoneName: matched.Name, Action: "failed", Message: "更新 DNS 失败: " + err.Error()}
			}
			return SyncResult{Hostname: host, ZoneName: matched.Name, Action: "updated", Message: "已更新 CNAME -> " + target}
		}
	}

	if _, err := c.CreateDNSRecord(ctx, matched.ID, input); err != nil {
		return SyncResult{Hostname: host, ZoneName: matched.Name, Action: "failed", Message: "创建 DNS 失败: " + err.Error()}
	}
	return SyncResult{Hostname: host, ZoneName: matched.Name, Action: "created", Message: "已自动创建 CNAME -> " + target}
}

// DeleteTunnelHostnameDNS removes a CNAME record for hostname ONLY if it points to <tunnelID>.cfargotunnel.com.
func (c *Client) DeleteTunnelHostnameDNS(ctx context.Context, hostname, tunnelID string) SyncResult {
	host := strings.ToLower(strings.TrimSuffix(strings.TrimSpace(hostname), "."))
	if host == "" || tunnelID == "" {
		return SyncResult{Hostname: hostname, Action: "skipped", Message: "空主机名"}
	}
	target := strings.ToLower(fmt.Sprintf("%s.cfargotunnel.com", tunnelID))

	zones, err := c.ListZones(ctx)
	if err != nil {
		return SyncResult{Hostname: host, Action: "failed", Message: "获取域名列表失败: " + err.Error()}
	}

	var matched *Zone
	for i := range zones {
		zn := strings.ToLower(zones[i].Name)
		if host == zn || strings.HasSuffix(host, "."+zn) {
			if matched == nil || len(zn) > len(matched.Name) {
				matched = &zones[i]
			}
		}
	}
	if matched == nil {
		return SyncResult{Hostname: host, Action: "skipped", Message: "未找到匹配的域名 Zone"}
	}

	q := url.Values{}
	q.Set("name", host)
	q.Set("type", "CNAME")
	q.Set("per_page", "20")
	var existing []DNSRecord
	path := fmt.Sprintf("/zones/%s/dns_records?%s", url.PathEscape(matched.ID), q.Encode())
	if err := c.do(ctx, http.MethodGet, path, nil, &existing); err != nil {
		return SyncResult{Hostname: host, ZoneName: matched.Name, Action: "failed", Message: err.Error()}
	}

	for _, rec := range existing {
		content := strings.ToLower(strings.TrimSuffix(strings.TrimSpace(rec.Content), "."))
		if strings.EqualFold(rec.Name, host) && rec.Type == "CNAME" && content == target {
			if err := c.DeleteDNSRecord(ctx, matched.ID, rec.ID); err != nil {
				return SyncResult{Hostname: host, ZoneName: matched.Name, Action: "failed", Message: "删除关联 DNS 失败: " + err.Error()}
			}
			return SyncResult{Hostname: host, ZoneName: matched.Name, Action: "deleted", Message: "已清理已移除域名的隧道 CNAME 记录"}
		}
	}

	return SyncResult{Hostname: host, ZoneName: matched.Name, Action: "skipped", Message: "无指向该隧道的 CNAME 记录，已跳过"}
}

// DeleteTunnelDNSRecords scans accessible zones and deletes ONLY CNAME records whose target equals <tunnelID>.cfargotunnel.com.
func (c *Client) DeleteTunnelDNSRecords(ctx context.Context, tunnelID string) []SyncResult {
	if tunnelID == "" {
		return []SyncResult{}
	}
	target := strings.ToLower(fmt.Sprintf("%s.cfargotunnel.com", tunnelID))

	zones, err := c.ListZones(ctx)
	if err != nil {
		return []SyncResult{{
			Hostname: target,
			Action:   "failed",
			Message:  "获取域名列表失败，未能清理 DNS: " + err.Error(),
		}}
	}

	results := make([]SyncResult, 0)
	for _, z := range zones {
		records, err := c.ListDNSRecords(ctx, z.ID, "", "CNAME")
		if err != nil {
			results = append(results, SyncResult{
				Hostname: z.Name,
				ZoneName: z.Name,
				Action:   "failed",
				Message:  "读取该域名 DNS 失败: " + err.Error(),
			})
			continue
		}
		for _, rec := range records {
			content := strings.ToLower(strings.TrimSuffix(strings.TrimSpace(rec.Content), "."))
			if rec.Type != "CNAME" || content != target {
				continue
			}
			if err := c.DeleteDNSRecord(ctx, z.ID, rec.ID); err != nil {
				results = append(results, SyncResult{
					Hostname: rec.Name,
					ZoneName: z.Name,
					Action:   "failed",
					Message:  "删除失败: " + err.Error(),
				})
			} else {
				results = append(results, SyncResult{
					Hostname: rec.Name,
					ZoneName: z.Name,
					Action:   "deleted",
					Message:  "已同步删除 CNAME -> " + target,
				})
			}
		}
	}
	return results
}
