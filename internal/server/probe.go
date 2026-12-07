package server

import (
	"bufio"
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"
)

type ServiceProbeResult struct {
	Reachable          bool   `json:"reachable"`
	Protocol           string `json:"protocol"`
	DetectedScheme     string `json:"detectedScheme,omitempty"`
	SuggestNoTLSVerify bool   `json:"suggestNoTLSVerify,omitempty"`
	Target             string `json:"target"`
	StatusCode         int    `json:"statusCode,omitempty"`
	LatencyMs          int64  `json:"latencyMs"`
	Message            string `json:"message"`
	TLSWarning         bool   `json:"tlsWarning,omitempty"`
}

func probeService(ctx context.Context, rawService string, noTLSVerify bool) ServiceProbeResult {
	return probeServiceWithMode(ctx, rawService, noTLSVerify, false)
}

func probeServiceWithMode(ctx context.Context, rawService string, noTLSVerify bool, autoDetect bool) ServiceProbeResult {
	svc := strings.TrimSpace(rawService)
	if svc == "" {
		return ServiceProbeResult{Reachable: false, Message: "请先填写内网服务地址"}
	}

	lower := strings.ToLower(svc)
	if strings.HasPrefix(lower, "http_status:") || lower == "hello_world" || lower == "bastion" {
		return ServiceProbeResult{
			Reachable: true,
			Protocol:  "builtin",
			Target:    svc,
			Message:   "Cloudflare 内置服务",
		}
	}

	normalized := svc
	if !strings.Contains(svc, "://") {
		normalized = "tcp://" + svc
	}

	u, err := url.Parse(normalized)
	if err != nil || u.Host == "" {
		return ServiceProbeResult{
			Reachable: false,
			Target:    svc,
			Message:   "服务地址格式不正确，例如 127.0.0.1:8080",
		}
	}

	scheme := strings.ToLower(u.Scheme)
	if autoDetect && scheme != "unix" {
		return autoDetectService(ctx, u, noTLSVerify)
	}

	probeCtx, cancel := context.WithTimeout(ctx, 4*time.Second)
	defer cancel()

	// Explicit HTTP / HTTPS probe
	if scheme == "http" || scheme == "https" {
		return probeHTTP(probeCtx, u.String(), scheme, u.Host, noTLSVerify)
	}

	// Explicit TCP-based protocols (tcp, ssh, rdp, smb)
	hostPort, errMsg := resolveHostPort(u, scheme)
	if errMsg != "" {
		return ServiceProbeResult{Reachable: false, Protocol: scheme, Target: u.Host, Message: errMsg}
	}

	start := time.Now()
	d := net.Dialer{Timeout: 3 * time.Second}
	conn, err := d.DialContext(probeCtx, "tcp", hostPort)
	latency := time.Since(start).Milliseconds()
	if err != nil {
		msg, _ := friendlyProbeError(err)
		return ServiceProbeResult{
			Reachable: false,
			Protocol:  scheme,
			Target:    hostPort,
			LatencyMs: latency,
			Message:   msg,
		}
	}
	_ = conn.Close()

	return ServiceProbeResult{
		Reachable:      true,
		Protocol:       scheme,
		DetectedScheme: scheme,
		Target:         hostPort,
		LatencyMs:      latency,
		Message:        fmt.Sprintf("TCP 端口连通 (%dms)", latency),
	}
}

// autoDetectService dials the TCP host:port, then sniffs SSH banner -> HTTPS/TLS -> HTTP -> well-known TCP protocols.
func autoDetectService(ctx context.Context, u *url.URL, currentNoTLSVerify bool) ServiceProbeResult {
	scheme := strings.ToLower(u.Scheme)
	hostPort, errMsg := resolveHostPort(u, scheme)
	if errMsg != "" {
		return ServiceProbeResult{Reachable: false, Target: u.Host, Message: errMsg}
	}

	totalCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()

	// 1. Basic TCP dial + quick server-first banner sniff (catches SSH on any port!)
	start := time.Now()
	d := net.Dialer{Timeout: 2500 * time.Millisecond}
	conn, err := d.DialContext(totalCtx, "tcp", hostPort)
	tcpLatency := time.Since(start).Milliseconds()
	if err != nil {
		msg, _ := friendlyProbeError(err)
		return ServiceProbeResult{
			Reachable: false,
			Target:    hostPort,
			LatencyMs: tcpLatency,
			Message:   msg,
		}
	}

	_ = conn.SetReadDeadline(time.Now().Add(250 * time.Millisecond))
	br := bufio.NewReaderSize(conn, 256)
	bannerBytes, _ := br.Peek(64)
	_ = conn.Close()

	if detected, desc := classifyServerBanner(bannerBytes); detected != "" {
		return ServiceProbeResult{
			Reachable:      true,
			Protocol:       detected,
			DetectedScheme: detected,
			Target:         hostPort,
			LatencyMs:      tcpLatency,
			Message:        fmt.Sprintf("已自动识别为 %s（%s, %dms）", strings.ToUpper(detected), desc, tcpLatency),
		}
	}

	// 2. Try TLS / HTTPS handshake
	if tlsOK, selfSigned, statusCode, httpLatency := probeTLSAndHTTPS(totalCtx, hostPort, u.RequestURI()); tlsOK {
		suggestSkip := selfSigned || currentNoTLSVerify
		msg := fmt.Sprintf("已自动识别为 HTTPS · HTTP %d (%dms)", statusCode, httpLatency)
		if statusCode == 0 {
			msg = fmt.Sprintf("已自动识别为 HTTPS/TLS (%dms)", httpLatency)
		}
		if selfSigned {
			msg += "（自签名证书，已自动勾选忽略TLS）"
		}
		return ServiceProbeResult{
			Reachable:          true,
			Protocol:           "https",
			DetectedScheme:     "https",
			SuggestNoTLSVerify: suggestSkip,
			Target:             hostPort,
			StatusCode:         statusCode,
			LatencyMs:          httpLatency,
			Message:            msg,
		}
	}

	// 3. Try plain HTTP
	httpURL := "http://" + hostPort
	if u.Path != "" && u.Path != "/" {
		httpURL += u.RequestURI()
	}
	httpRes := probeHTTP(totalCtx, httpURL, "http", hostPort, false)
	if httpRes.Reachable {
		httpRes.DetectedScheme = "http"
		httpRes.Message = fmt.Sprintf("已自动识别为 HTTP · HTTP %d (%dms)", httpRes.StatusCode, httpRes.LatencyMs)
		return httpRes
	}

	// 4. Fallback to well-known port protocol or generic TCP
	fallback := inferFallbackScheme(hostPort)
	return ServiceProbeResult{
		Reachable:      true,
		Protocol:       fallback,
		DetectedScheme: fallback,
		Target:         hostPort,
		LatencyMs:      tcpLatency,
		Message:        fmt.Sprintf("已自动识别为 %s 端口连通 (%dms)", strings.ToUpper(fallback), tcpLatency),
	}
}

func classifyServerBanner(banner []byte) (scheme string, desc string) {
	if len(banner) == 0 {
		return "", ""
	}
	text := strings.TrimSpace(string(banner))
	if strings.HasPrefix(text, "SSH-") {
		line := strings.SplitN(text, "\n", 2)[0]
		line = strings.TrimSpace(line)
		if len(line) > 36 {
			line = line[:36]
		}
		return "ssh", line
	}
	return "", ""
}

func inferFallbackScheme(hostPort string) string {
	_, port, err := net.SplitHostPort(hostPort)
	if err != nil {
		return "tcp"
	}
	switch port {
	case "22":
		return "ssh"
	case "3389":
		return "rdp"
	case "445":
		return "smb"
	default:
		return "tcp"
	}
}

func probeTLSAndHTTPS(ctx context.Context, hostPort, reqURI string) (isTLS bool, selfSigned bool, statusCode int, latencyMs int64) {
	start := time.Now()
	host, _, _ := net.SplitHostPort(hostPort)

	dialer := &tls.Dialer{
		NetDialer: &net.Dialer{Timeout: 1800 * time.Millisecond},
		Config: &tls.Config{
			ServerName:         host,
			InsecureSkipVerify: true, //nolint:gosec // probing whether port speaks TLS
		},
	}
	tlsConn, err := dialer.DialContext(ctx, "tcp", hostPort)
	if err != nil {
		return false, false, 0, time.Since(start).Milliseconds()
	}
	_ = tlsConn.Close()

	// Port definitely speaks TLS! Now test HTTPS with strict cert verification first.
	targetURL := "https://" + hostPort
	if reqURI != "" && reqURI != "/" {
		targetURL += reqURI
	}

	strictRes := probeHTTP(ctx, targetURL, "https", hostPort, false)
	if strictRes.Reachable {
		return true, false, strictRes.StatusCode, strictRes.LatencyMs
	}

	insecureRes := probeHTTP(ctx, targetURL, "https", hostPort, true)
	if insecureRes.Reachable {
		return true, true, insecureRes.StatusCode, insecureRes.LatencyMs
	}

	return true, strictRes.TLSWarning, 0, time.Since(start).Milliseconds()
}

func probeHTTP(ctx context.Context, targetURL, scheme, hostDisplay string, noTLSVerify bool) ServiceProbeResult {
	start := time.Now()
	tr := &http.Transport{
		DialContext: (&net.Dialer{
			Timeout: 2500 * time.Millisecond,
		}).DialContext,
		TLSHandshakeTimeout: 2500 * time.Millisecond,
		TLSClientConfig: &tls.Config{
			InsecureSkipVerify: noTLSVerify, //nolint:gosec // user explicitly tests self-signed origin
		},
		DisableKeepAlives: true,
	}
	defer tr.CloseIdleConnections()

	client := &http.Client{
		Transport: tr,
		Timeout:   3 * time.Second,
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, targetURL, nil)
	if err != nil {
		return ServiceProbeResult{Reachable: false, Protocol: scheme, Target: hostDisplay, Message: "构造请求失败: " + err.Error()}
	}
	req.Header.Set("User-Agent", "CF-Panel-Probe/1.0")

	resp, err := client.Do(req)
	latency := time.Since(start).Milliseconds()
	if err != nil {
		msg, isTLS := friendlyProbeError(err)
		return ServiceProbeResult{
			Reachable:  false,
			Protocol:   scheme,
			Target:     hostDisplay,
			LatencyMs:  latency,
			Message:    msg,
			TLSWarning: isTLS,
		}
	}
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
	_ = resp.Body.Close()

	return ServiceProbeResult{
		Reachable:  true,
		Protocol:   scheme,
		Target:     hostDisplay,
		StatusCode: resp.StatusCode,
		LatencyMs:  latency,
		Message:    fmt.Sprintf("连通 · HTTP %d (%dms)", resp.StatusCode, latency),
	}
}

func resolveHostPort(u *url.URL, scheme string) (string, string) {
	hostPort := u.Host
	if _, _, splitErr := net.SplitHostPort(hostPort); splitErr == nil {
		return hostPort, ""
	}
	defaultPorts := map[string]string{
		"http":  "80",
		"https": "443",
		"ssh":   "22",
		"rdp":   "3389",
		"smb":   "445",
	}
	if dp, ok := defaultPorts[scheme]; ok {
		return net.JoinHostPort(u.Hostname(), dp), ""
	}
	return "", "请指定端口号，例如 127.0.0.1:8080"
}

func friendlyProbeError(err error) (string, bool) {
	if err == nil {
		return "", false
	}
	s := err.Error()
	lower := strings.ToLower(s)

	if strings.Contains(lower, "x509:") || strings.Contains(lower, "certificate") || strings.Contains(lower, "tls:") {
		return "HTTPS 证书校验失败（自签名证书请勾选右侧「忽略TLS」）", true
	}
	if strings.Contains(lower, "connection refused") || strings.Contains(lower, "actively refused") {
		return "端口拒绝连接（服务未启动或端口号填错）", false
	}
	if errors.Is(err, context.DeadlineExceeded) || strings.Contains(lower, "timeout") || strings.Contains(lower, "i/o timeout") {
		return "连接超时（检查 IP/端口、防火墙或 Docker 网络模式）", false
	}
	if strings.Contains(lower, "no such host") || strings.Contains(lower, "lookup") {
		return "无法解析主机名（请检查地址拼写或 Docker 网络）", false
	}
	return "连接失败: " + s, false
}

func (s *Server) handleProbeService(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Service     string `json:"service"`
		NoTLSVerify bool   `json:"noTLSVerify"`
		AutoDetect  bool   `json:"autoDetect"`
	}
	if err := decodeJSON(r, &body); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	res := probeServiceWithMode(r.Context(), body.Service, body.NoTLSVerify, body.AutoDetect)
	writeJSON(w, http.StatusOK, res)
}
