package runner

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"cf-panel/internal/store"
)

type fakeProcess struct {
	pid    int
	doneCh chan struct{}
	once   sync.Once
	err    error
}

func newFakeProcess(pid int) *fakeProcess {
	return &fakeProcess{pid: pid, doneCh: make(chan struct{})}
}

func (f *fakeProcess) PID() int { return f.pid }
func (f *fakeProcess) Kill() error {
	f.exit(errors.New("killed"))
	return nil
}
func (f *fakeProcess) Wait() error {
	<-f.doneCh
	return f.err
}
func (f *fakeProcess) exit(err error) {
	f.once.Do(func() {
		f.err = err
		close(f.doneCh)
	})
}

func TestAutoReconnectOnNetworkRestore(t *testing.T) {
	st, err := store.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	_, err = st.UpdateHealthConfig(store.HealthConfig{
		Enabled:                   true,
		CheckIntervalSec:          5,
		FailureThreshold:          2,
		StartupGraceSec:           1,
		ReconnectBackoffSec:       1,
		MaxBackoffSec:             5,
		AutoReconnectOnNetRestore: true,
		NetRestoreWaitSec:         1,
		ProbeTargets:              []string{"1.1.1.1:443"},
	})
	if err != nil {
		t.Fatal(err)
	}

	mgr := NewManager(st)
	defer mgr.Shutdown()

	var netOnline atomic.Bool
	netOnline.Store(true)

	var healthReady atomic.Bool
	healthReady.Store(true)

	var spawnCount atomic.Int32
	var mu sync.Mutex
	var lastProc *fakeProcess

	mgr.probeNetworkFunc = func(ctx context.Context, targets []string) NetworkProbeResult {
		if netOnline.Load() {
			return NetworkProbeResult{Online: true, Target: "1.1.1.1:443", LatencyMs: 12}
		}
		return NetworkProbeResult{Online: false, Err: "network unreachable"}
	}
	mgr.probeHealthFunc = func(ctx context.Context, metricsPort int) HealthProbeResult {
		if healthReady.Load() {
			return HealthProbeResult{Ready: true, HAConnections: 4}
		}
		return HealthProbeResult{Ready: false, HAConnections: 0, Err: "/ready 503"}
	}
	mgr.spawnProcessFunc = func(ctx context.Context, binary string, cfg store.LocalRunnerConfig, metricsPort int, onLine func(stream, line string)) (processHandle, error) {
		n := spawnCount.Add(1)
		p := newFakeProcess(int(1000 + n))
		mu.Lock()
		lastProc = p
		mu.Unlock()
		return p, nil
	}

	snap, err := mgr.UpsertRunner(store.LocalRunnerConfig{
		Name:     "test-tunnel",
		Token:    "secret-token-1234567890",
		Protocol: "http2",
	})
	if err != nil {
		t.Fatal(err)
	}

	// 1. Start runner while online
	if err := mgr.StartRunner(snap.ID); err != nil {
		t.Fatal(err)
	}
	if spawnCount.Load() != 1 {
		t.Fatalf("expected 1 spawn, got %d", spawnCount.Load())
	}

	// Health check marks it healthy
	mgr.RunHealthCheckTick()
	list := mgr.ListRunners()
	if list[0].State != StateHealthy || list[0].HAConnections != 4 {
		t.Fatalf("expected healthy with 4 HA conns, got state=%s ha=%d", list[0].State, list[0].HAConnections)
	}

	// 2. Simulate internet disconnect + stale /ready
	netOnline.Store(false)
	healthReady.Store(false)
	mgr.RunHealthCheckTick()

	list = mgr.ListRunners()
	if mgr.GetNetworkStatus().Online {
		t.Fatal("expected network offline")
	}
	if list[0].State != StateOffline {
		t.Fatalf("expected runner offline, got %s", list[0].State)
	}

	// 3. Simulate internet restored while tunnel stays stale (not ready) -> must force restart!
	netOnline.Store(true)
	mgr.RunHealthCheckTick()

	// Wait for NetRestoreWaitSec (1s) + restart
	deadline := time.Now().Add(4 * time.Second)
	for time.Now().Before(deadline) {
		if spawnCount.Load() >= 2 {
			break
		}
		time.Sleep(100 * time.Millisecond)
	}
	if spawnCount.Load() < 2 {
		t.Fatalf("expected forced reconnect spawn >= 2 after network restore with stale socket, got %d", spawnCount.Load())
	}

	// Now simulate healthy after restart
	healthReady.Store(true)
	mgr.RunHealthCheckTick()
	list = mgr.ListRunners()
	if list[0].State != StateHealthy {
		t.Fatalf("expected healthy after reconnect, got %s", list[0].State)
	}
	if list[0].ReconnectCount < 1 {
		t.Fatalf("expected reconnectCount >= 1, got %d", list[0].ReconnectCount)
	}

	// 4. Simulate manual stop -> must not restart on ticks
	if err := mgr.StopRunner(snap.ID); err != nil {
		t.Fatal(err)
	}
	countAfterStop := spawnCount.Load()
	mgr.RunHealthCheckTick()
	if spawnCount.Load() != countAfterStop {
		t.Fatalf("expected no respawn after manual stop")
	}

	// Silence unused var
	mu.Lock()
	_ = lastProc
	mu.Unlock()
}

func TestAutoRestartOnConsecutiveHealthFailures(t *testing.T) {
	st, err := store.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	_, _ = st.UpdateHealthConfig(store.HealthConfig{
		Enabled:                   true,
		CheckIntervalSec:          5,
		FailureThreshold:          2,
		StartupGraceSec:           0,
		ReconnectBackoffSec:       1,
		MaxBackoffSec:             5,
		AutoReconnectOnNetRestore: true,
		NetRestoreWaitSec:         1,
		ProbeTargets:              []string{"1.1.1.1:443"},
	})

	mgr := NewManager(st)
	defer mgr.Shutdown()

	var spawnCount atomic.Int32
	mgr.probeNetworkFunc = func(ctx context.Context, targets []string) NetworkProbeResult {
		return NetworkProbeResult{Online: true, Target: "1.1.1.1:443", LatencyMs: 10}
	}
	mgr.probeHealthFunc = func(ctx context.Context, metricsPort int) HealthProbeResult {
		return HealthProbeResult{Ready: false, HAConnections: 0, Err: "/ready 503"}
	}
	mgr.spawnProcessFunc = func(ctx context.Context, binary string, cfg store.LocalRunnerConfig, metricsPort int, onLine func(stream, line string)) (processHandle, error) {
		n := spawnCount.Add(1)
		return newFakeProcess(int(2000 + n)), nil
	}

	snap, _ := mgr.UpsertRunner(store.LocalRunnerConfig{Name: "stale-tunnel", Token: "tok-1234567890"})
	if err := mgr.StartRunner(snap.ID); err != nil {
		t.Fatal(err)
	}
	// Backdate startedAt past StartupGraceSec
	mgr.mu.Lock()
	past := time.Now().Add(-30 * time.Second)
	mgr.runners[snap.ID].startedAt = &past
	mgr.mu.Unlock()

	// Failure 1 -> degraded, not restarted yet
	mgr.RunHealthCheckTick()
	if spawnCount.Load() != 1 {
		t.Fatalf("expected no restart on first failure, got spawnCount=%d", spawnCount.Load())
	}

	// Failure 2 -> reaches threshold 2 -> auto restart!
	mgr.RunHealthCheckTick()
	if spawnCount.Load() != 2 {
		t.Fatalf("expected auto restart on second failure, got spawnCount=%d", spawnCount.Load())
	}
}
