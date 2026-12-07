package runner

import (
	"context"
	"net"
	"sync"
	"time"
)

// NetworkStatus represents the latest internet/Cloudflare reachability check.
type NetworkStatus struct {
	Online           bool       `json:"online"`
	CheckedAt        time.Time  `json:"checkedAt"`
	LastOfflineAt    *time.Time `json:"lastOfflineAt,omitempty"`
	LastOnlineAt     *time.Time `json:"lastOnlineAt,omitempty"`
	LatencyMs        int64      `json:"latencyMs"`
	ActiveTarget     string     `json:"activeTarget,omitempty"`
	ConsecutiveFails int        `json:"consecutiveFails"`
	Error            string     `json:"error,omitempty"`
}

// NetworkProbeResult is returned by a single probe pass.
type NetworkProbeResult struct {
	Online    bool
	Target    string
	LatencyMs int64
	Err       string
}

// DefaultNetworkProbe dials all targets concurrently and succeeds as soon as any target connects.
func DefaultNetworkProbe(ctx context.Context, targets []string) NetworkProbeResult {
	if len(targets) == 0 {
		targets = []string{"1.1.1.1:443", "api.cloudflare.com:443", "223.5.5.5:443"}
	}

	probeCtx, cancel := context.WithTimeout(ctx, 3500*time.Millisecond)
	defer cancel()

	type attempt struct {
		target    string
		latencyMs int64
		err       error
	}

	resCh := make(chan attempt, len(targets))
	var wg sync.WaitGroup
	for _, target := range targets {
		wg.Add(1)
		go func(addr string) {
			defer wg.Done()
			start := time.Now()
			d := net.Dialer{Timeout: 3 * time.Second}
			conn, err := d.DialContext(probeCtx, "tcp", addr)
			if err == nil {
				_ = conn.Close()
				resCh <- attempt{target: addr, latencyMs: time.Since(start).Milliseconds()}
				return
			}
			resCh <- attempt{target: addr, err: err}
		}(target)
	}

	go func() {
		wg.Wait()
		close(resCh)
	}()

	var lastErr string
	for a := range resCh {
		if a.err == nil {
			cancel()
			return NetworkProbeResult{
				Online:    true,
				Target:    a.target,
				LatencyMs: a.latencyMs,
			}
		}
		lastErr = a.err.Error()
	}

	return NetworkProbeResult{
		Online: false,
		Err:    lastErr,
	}
}
