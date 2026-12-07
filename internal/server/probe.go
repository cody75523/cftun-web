package server

import (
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
	Reachable  bool   `json:"reachable"`
	Protocol   string `json:"protocol"`
	Target     string `json:"target"`
	StatusCode int    `json:"statusCode,omitempty"`
	LatencyMs  int64  `json:"latencyMs"`
	Message    string `json:"message"`
	TLSWarning bool   `json:"tlsWarning,omitempty"`
}

func probeService(ctx context.Context, rawService string, noTLSVerify bool) ServiceProbeResult {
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

	// If user typed bare host:port without scheme, assume tcp
	normalized := svc
	if !strings.Contains(svc, "://") {
		normalized = "tcp://" + svc
	}

	u, err := url.Parse(normalized)
	if err != nil || u.Host == "" {
		return ServiceProbeResult{
			Reachable: false,
			Target:    svc,
			Message:   "服务地址格式不正确，例如 http://127.0.0.1:8080",
		}
	}

	scheme := strings.ToLower(u.Scheme)
	probeCtx, cancel := context.WithTimeout(ctx, 4*time.Second)
	defer cancel()

	// HTTP / HTTPS probe
	if scheme == "http" || scheme == "https" {
		start := time.Now()
		tr := &http.Transport{
			DialContext: (&net.Dialer{
				Timeout: 3 * time.Second,
			}).DialContext,
			TLSHandshakeTimeout: 3 * time.Second,
			TLSClientConfig: &tls.Config{
				InsecureSkipVerify: noTLSVerify, //nolint:gosec // user explicitly tests self-signed origin
			},
			DisableKeepAlives: true,
		}
		defer tr.CloseIdleConnections()

		client := &http.Client{
			Transport: tr,
			Timeout:   4 * time.Second,
			CheckRedirect: func(req *http.Request, via []*http.Request) error {
				return http.ErrUseLastResponse
			},
		}

		req, err := http.NewRequestWithContext(probeCtx, http.MethodGet, u.String(), nil)
		if err != nil {
			return ServiceProbeResult{Reachable: false, Protocol: scheme, Target: u.Host, Message: "构造请求失败: " + err.Error()}
		}
		req.Header.Set("User-Agent", "CF-Panel-Probe/1.0")

		resp, err := client.Do(req)
		latency := time.Since(start).Milliseconds()
		if err != nil {
			msg, isTLS := friendlyProbeError(err)
			return ServiceProbeResult{
				Reachable:  false,
				Protocol:   scheme,
				Target:     u.Host,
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
			Target:     u.Host,
			StatusCode: resp.StatusCode,
			LatencyMs:  latency,
			Message:    fmt.Sprintf("连通 · HTTP %d (%dms)", resp.StatusCode, latency),
		}
	}

	// TCP-based protocols (tcp, ssh, rdp, smb, unix-like)
	hostPort := u.Host
	if _, _, splitErr := net.SplitHostPort(hostPort); splitErr != nil {
		defaultPorts := map[string]string{
			"ssh": "22",
			"rdp": "3389",
			"smb": "445",
		}
		if dp, ok := defaultPorts[scheme]; ok {
			hostPort = net.JoinHostPort(u.Hostname(), dp)
		} else {
			return ServiceProbeResult{
				Reachable: false,
				Protocol:  scheme,
				Target:    u.Host,
				Message:   "请指定端口号，例如 tcp://127.0.0.1:22",
			}
		}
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
		Reachable: true,
		Protocol:  scheme,
		Target:    hostPort,
		LatencyMs: latency,
		Message:   fmt.Sprintf("TCP 端口连通 (%dms)", latency),
	}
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
	}
	if err := decodeJSON(r, &body); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	res := probeService(r.Context(), body.Service, body.NoTLSVerify)
	writeJSON(w, http.StatusOK, res)
}
