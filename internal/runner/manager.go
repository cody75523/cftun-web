package runner

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"time"

	"cf-panel/internal/store"
)

const (
	StateStopped      = "stopped"
	StateStarting     = "starting"
	StateHealthy      = "healthy"
	StateDegraded     = "degraded"
	StateOffline      = "offline"
	StateReconnecting = "reconnecting"
	StateError        = "error"
)

type LogEntry struct {
	Timestamp time.Time `json:"timestamp"`
	Stream    string    `json:"stream"` // stdout, stderr, system
	Level     string    `json:"level"`  // info, warn, error, debug, system
	Message   string    `json:"message"`
}

type HealthEvent struct {
	ID         string    `json:"id"`
	Timestamp  time.Time `json:"timestamp"`
	Level      string    `json:"level"` // info, warn, error, success
	Type       string    `json:"type"`  // network_offline, network_restored, auto_reconnect, process_exit, health_recovered, started, stopped
	RunnerID   string    `json:"runnerId,omitempty"`
	RunnerName string    `json:"runnerName,omitempty"`
	Message    string    `json:"message"`
}

type RunnerSnapshot struct {
	ID                     string     `json:"id"`
	Name                   string     `json:"name"`
	TunnelID               string     `json:"tunnelId,omitempty"`
	TokenMasked            string     `json:"tokenMasked"`
	Protocol               string     `json:"protocol"`
	AutoStart              bool       `json:"autoStart"`
	ExtraArgs              []string   `json:"extraArgs,omitempty"`
	MetricsPort            int        `json:"metricsPort"`
	DesiredRunning         bool       `json:"desiredRunning"`
	State                  string     `json:"state"`
	PID                    int        `json:"pid"`
	StartedAt              *time.Time `json:"startedAt,omitempty"`
	LastHealthyAt          *time.Time `json:"lastHealthyAt,omitempty"`
	LastError              string     `json:"lastError,omitempty"`
	Ready                  bool       `json:"ready"`
	HAConnections          int        `json:"haConnections"`
	ConsecutiveHealthFails int        `json:"consecutiveHealthFails"`
	ReconnectCount         int        `json:"reconnectCount"`
	NextRetryAt            *time.Time `json:"nextRetryAt,omitempty"`
}

type CloudflaredInfo struct {
	Found    bool         `json:"found"`
	Path     string       `json:"path"`
	Version  string       `json:"version,omitempty"`
	Error    string       `json:"error,omitempty"`
	Platform PlatformSpec `json:"platform"`
}

type SSEMessage struct {
	Event string `json:"event"`
	Data  any    `json:"data"`
}

type HealthProbeResult struct {
	Ready         bool
	HAConnections int
	Err           string
}

type processHandle interface {
	PID() int
	Kill() error
	Wait() error
}

type osProcessHandle struct {
	cmd *exec.Cmd
}

func (h *osProcessHandle) PID() int {
	if h.cmd != nil && h.cmd.Process != nil {
		return h.cmd.Process.Pid
	}
	return 0
}

func (h *osProcessHandle) Kill() error {
	if h.cmd == nil || h.cmd.Process == nil {
		return nil
	}
	return h.cmd.Process.Kill()
}

func (h *osProcessHandle) Wait() error {
	if h.cmd == nil {
		return nil
	}
	return h.cmd.Wait()
}

type runnerRuntime struct {
	cfg                    store.LocalRunnerConfig
	desiredRunning         bool
	state                  string
	proc                   processHandle
	gen                    uint64 // generation counter to ignore stale wait exits
	metricsPort            int
	startedAt              *time.Time
	lastHealthyAt          *time.Time
	lastError              string
	ready                  bool
	haConnections          int
	consecutiveHealthFails int
	reconnectCount         int
	backoffStep            int
	nextRetryAt            *time.Time
	restoring              bool // guards concurrent net-restore wait goroutines

	logs []LogEntry
}

// Manager supervises local cloudflared instances, network connectivity, health checks, and auto-reconnect.
type Manager struct {
	store *store.Store

	mu          sync.RWMutex
	runners     map[string]*runnerRuntime
	netStatus   NetworkStatus
	events      []HealthEvent
	subscribers map[chan SSEMessage]struct{}
	rootCtx     context.Context
	cancel      context.CancelFunc
	httpClient  *http.Client

	// Injectable hooks for deterministic testing
	probeNetworkFunc func(ctx context.Context, targets []string) NetworkProbeResult
	probeHealthFunc  func(ctx context.Context, metricsPort int) HealthProbeResult
	spawnProcessFunc func(ctx context.Context, binary string, cfg store.LocalRunnerConfig, metricsPort int, onLine func(stream, line string)) (processHandle, error)
}

func NewManager(st *store.Store) *Manager {
	ctx, cancel := context.WithCancel(context.Background())
	m := &Manager{
		store:       st,
		runners:     make(map[string]*runnerRuntime),
		netStatus:   NetworkStatus{Online: true, CheckedAt: time.Now()},
		events:      make([]HealthEvent, 0, 128),
		subscribers: make(map[chan SSEMessage]struct{}),
		rootCtx:     ctx,
		cancel:      cancel,
		httpClient:  &http.Client{Timeout: 3 * time.Second},
	}
	m.probeNetworkFunc = DefaultNetworkProbe
	m.probeHealthFunc = m.defaultHealthProbe
	m.spawnProcessFunc = m.defaultSpawnProcess

	cfg := st.GetConfig()
	for _, rc := range cfg.Runners {
		m.runners[rc.ID] = &runnerRuntime{
			cfg:   rc,
			state: StateStopped,
			logs:  make([]LogEntry, 0, 256),
		}
	}
	// Restore persisted health / reconnect event history from SQLite
	for _, rec := range st.ListHealthEvents(120) {
		m.events = append(m.events, HealthEvent{
			ID:         rec.ID,
			Timestamp:  rec.Timestamp,
			Level:      rec.Level,
			Type:       rec.Type,
			RunnerID:   rec.RunnerID,
			RunnerName: rec.RunnerName,
			Message:    rec.Message,
		})
	}
	return m
}

// Start begins background network monitoring, health supervision, and auto-starts configured runners.
func (m *Manager) Start() {
	// Perform initial network probe
	m.checkNetworkOnce(true)

	// Auto-start runners marked AutoStart
	m.mu.RLock()
	autoIDs := make([]string, 0)
	for id, rt := range m.runners {
		if rt.cfg.AutoStart {
			autoIDs = append(autoIDs, id)
		}
	}
	m.mu.RUnlock()

	for _, id := range autoIDs {
		if err := m.StartRunner(id); err != nil {
			m.addEvent("error", "process_exit", id, "", "开机自启隧道失败: "+err.Error())
		}
	}

	go m.supervisorLoop()
}

// Shutdown cleanly stops background monitoring and all managed cloudflared processes.
func (m *Manager) Shutdown() {
	m.cancel()
	m.mu.RLock()
	ids := make([]string, 0, len(m.runners))
	for id := range m.runners {
		ids = append(ids, id)
	}
	m.mu.RUnlock()
	for _, id := range ids {
		_ = m.StopRunner(id)
	}
}

func (m *Manager) Subscribe() chan SSEMessage {
	ch := make(chan SSEMessage, 64)
	m.mu.Lock()
	m.subscribers[ch] = struct{}{}
	m.mu.Unlock()
	return ch
}

func (m *Manager) Unsubscribe(ch chan SSEMessage) {
	m.mu.Lock()
	delete(m.subscribers, ch)
	m.mu.Unlock()
}

func (m *Manager) broadcast(event string, data any) {
	m.mu.RLock()
	subs := make([]chan SSEMessage, 0, len(m.subscribers))
	for ch := range m.subscribers {
		subs = append(subs, ch)
	}
	m.mu.RUnlock()

	msg := SSEMessage{Event: event, Data: data}
	for _, ch := range subs {
		select {
		case ch <- msg:
		default:
		}
	}
}

func (m *Manager) addEvent(level, typ, runnerID, runnerName, message string) {
	ev := HealthEvent{
		ID:         store.NewID(),
		Timestamp:  time.Now(),
		Level:      level,
		Type:       typ,
		RunnerID:   runnerID,
		RunnerName: runnerName,
		Message:    message,
	}
	m.mu.Lock()
	if runnerName == "" && runnerID != "" {
		if rt, ok := m.runners[runnerID]; ok {
			ev.RunnerName = rt.cfg.Name
		}
	}
	m.events = append([]HealthEvent{ev}, m.events...)
	if len(m.events) > 120 {
		m.events = m.events[:120]
	}
	m.mu.Unlock()
	_ = m.store.AppendHealthEvent(store.HealthEventRecord{
		ID:         ev.ID,
		Timestamp:  ev.Timestamp,
		Level:      ev.Level,
		Type:       ev.Type,
		RunnerID:   ev.RunnerID,
		RunnerName: ev.RunnerName,
		Message:    ev.Message,
	})
	m.broadcast("health_event", ev)
}

func detectLogLevel(stream, line string) string {
	if stream == "system" {
		if strings.Contains(line, "[错误]") {
			return "error"
		}
		if strings.Contains(line, "[警告]") {
			return "warn"
		}
		return "system"
	}

	// cloudflared default text format: "2026-12-07T04:31:31Z INF ..." / WRN / ERR / FTL / DBG
	fields := strings.Fields(line)
	if len(fields) >= 2 {
		switch fields[1] {
		case "ERR", "FTL", "ERROR", "FATAL":
			return "error"
		case "WRN", "WARN", "WARNING":
			return "warn"
		case "INF", "INFO":
			return "info"
		case "DBG", "DEBUG":
			return "debug"
		}
	}

	lower := strings.ToLower(line)
	if strings.Contains(lower, "level=error") || strings.Contains(lower, "level=fatal") || strings.Contains(line, " ERR ") {
		return "error"
	}
	if strings.Contains(lower, "level=warn") || strings.Contains(line, " WRN ") {
		return "warn"
	}
	if strings.Contains(lower, "level=debug") || strings.Contains(line, " DBG ") {
		return "debug"
	}
	return "info"
}

func (m *Manager) appendLog(runnerID, stream, line string) {
	m.mu.Lock()
	rt, ok := m.runners[runnerID]
	if !ok {
		m.mu.Unlock()
		return
	}
	// Redact token if it ever appears in output
	if rt.cfg.Token != "" && strings.Contains(line, rt.cfg.Token) {
		line = strings.ReplaceAll(line, rt.cfg.Token, "***REDACTED***")
	}
	entry := LogEntry{
		Timestamp: time.Now(),
		Stream:    stream,
		Level:     detectLogLevel(stream, line),
		Message:   line,
	}
	rt.logs = append(rt.logs, entry)
	if len(rt.logs) > 500 {
		rt.logs = rt.logs[len(rt.logs)-500:]
	}
	m.mu.Unlock()
	m.broadcast("runner_log", map[string]any{
		"runnerId": runnerID,
		"entry":    entry,
	})
}

func (m *Manager) GetNetworkStatus() NetworkStatus {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.netStatus
}

func (m *Manager) GetEvents() []HealthEvent {
	m.mu.RLock()
	defer m.mu.RUnlock()
	out := make([]HealthEvent, len(m.events))
	copy(out, m.events)
	return out
}

func (m *Manager) GetLogs(runnerID string) []LogEntry {
	m.mu.RLock()
	defer m.mu.RUnlock()
	rt, ok := m.runners[runnerID]
	if !ok {
		return []LogEntry{}
	}
	out := make([]LogEntry, len(rt.logs))
	copy(out, rt.logs)
	return out
}

func (m *Manager) ClearLogs(runnerID string) {
	m.mu.Lock()
	if rt, ok := m.runners[runnerID]; ok {
		rt.logs = rt.logs[:0]
	}
	m.mu.Unlock()
}

func (m *Manager) ListRunners() []RunnerSnapshot {
	cfg := m.store.GetConfig()
	m.mu.RLock()
	defer m.mu.RUnlock()
	out := make([]RunnerSnapshot, 0, len(cfg.Runners))
	for _, rc := range cfg.Runners {
		if rt, ok := m.runners[rc.ID]; ok {
			out = append(out, snapshotLocked(rt))
		}
	}
	return out
}

func snapshotLocked(rt *runnerRuntime) RunnerSnapshot {
	pid := 0
	if rt.proc != nil {
		pid = rt.proc.PID()
	}
	return RunnerSnapshot{
		ID:                     rt.cfg.ID,
		Name:                   rt.cfg.Name,
		TunnelID:               rt.cfg.TunnelID,
		TokenMasked:            store.MaskSecret(rt.cfg.Token),
		Protocol:               rt.cfg.Protocol,
		AutoStart:              rt.cfg.AutoStart,
		ExtraArgs:              append([]string(nil), rt.cfg.ExtraArgs...),
		MetricsPort:            rt.metricsPort,
		DesiredRunning:         rt.desiredRunning,
		State:                  rt.state,
		PID:                    pid,
		StartedAt:              rt.startedAt,
		LastHealthyAt:          rt.lastHealthyAt,
		LastError:              rt.lastError,
		Ready:                  rt.ready,
		HAConnections:          rt.haConnections,
		ConsecutiveHealthFails: rt.consecutiveHealthFails,
		ReconnectCount:         rt.reconnectCount,
		NextRetryAt:            rt.nextRetryAt,
	}
}

func (m *Manager) broadcastRunner(id string) {
	m.mu.RLock()
	rt, ok := m.runners[id]
	if !ok {
		m.mu.RUnlock()
		return
	}
	snap := snapshotLocked(rt)
	m.mu.RUnlock()
	m.broadcast("runner_status", snap)
}

func (m *Manager) UpsertRunner(rc store.LocalRunnerConfig) (RunnerSnapshot, error) {
	if strings.TrimSpace(rc.Name) == "" {
		return RunnerSnapshot{}, errors.New("运行实例名称不能为空")
	}
	if rc.ID == "" && strings.TrimSpace(rc.Token) == "" {
		return RunnerSnapshot{}, errors.New("Tunnel Token 不能为空")
	}
	saved, err := m.store.UpsertRunner(rc)
	if err != nil {
		return RunnerSnapshot{}, err
	}

	m.mu.Lock()
	rt, ok := m.runners[saved.ID]
	if !ok {
		rt = &runnerRuntime{
			cfg:   saved,
			state: StateStopped,
			logs:  make([]LogEntry, 0, 256),
		}
		m.runners[saved.ID] = rt
	} else {
		rt.cfg = saved
	}
	snap := snapshotLocked(rt)
	m.mu.Unlock()
	m.broadcast("runner_status", snap)
	return snap, nil
}

func (m *Manager) DeleteRunner(id string) error {
	_ = m.StopRunner(id)
	m.mu.Lock()
	delete(m.runners, id)
	m.mu.Unlock()
	return m.store.DeleteRunner(id)
}

func (m *Manager) StartRunner(id string) error {
	m.mu.Lock()
	rt, ok := m.runners[id]
	if !ok {
		m.mu.Unlock()
		return errors.New("未找到该本地运行实例")
	}
	if rt.proc != nil {
		m.mu.Unlock()
		return nil
	}
	rt.desiredRunning = true
	rt.backoffStep = 0
	rt.nextRetryAt = nil
	rt.lastError = ""
	online := m.netStatus.Online
	m.mu.Unlock()

	if !online {
		m.mu.Lock()
		rt.state = StateOffline
		rt.lastError = "当前网络已断开，已加入自动重连队列，网络恢复后将自动启动"
		m.mu.Unlock()
		m.appendLog(id, "system", "[自愈] 当前处于断网状态，等待网络恢复后自动启动隧道")
		m.addEvent("warn", "network_offline", id, rt.cfg.Name, "当前断网，等待网络恢复后自动启动")
		m.broadcastRunner(id)
		return nil
	}

	return m.launchProcess(id, false)
}

func (m *Manager) StopRunner(id string) error {
	m.mu.Lock()
	rt, ok := m.runners[id]
	if !ok {
		m.mu.Unlock()
		return errors.New("未找到该本地运行实例")
	}
	rt.desiredRunning = false
	rt.nextRetryAt = nil
	rt.backoffStep = 0
	rt.consecutiveHealthFails = 0
	rt.ready = false
	rt.haConnections = 0
	rt.state = StateStopped
	rt.startedAt = nil
	rt.gen++ // invalidate any active watcher
	proc := rt.proc
	rt.proc = nil
	name := rt.cfg.Name
	m.mu.Unlock()

	if proc != nil {
		_ = proc.Kill()
		m.appendLog(id, "system", "[系统] 已手动停止 cloudflared 进程")
		m.addEvent("info", "stopped", id, name, "已手动停止隧道")
	}
	m.broadcastRunner(id)
	return nil
}

func (m *Manager) RestartRunner(id string) error {
	return m.restartInternal(id, "manual_restart", "正在手动重启隧道...")
}

func (m *Manager) restartInternal(id, reason, note string) error {
	m.mu.Lock()
	rt, ok := m.runners[id]
	if !ok {
		m.mu.Unlock()
		return errors.New("未找到该本地运行实例")
	}
	rt.desiredRunning = true
	rt.state = StateReconnecting
	rt.ready = false
	rt.haConnections = 0
	rt.consecutiveHealthFails = 0
	rt.nextRetryAt = nil
	rt.gen++
	proc := rt.proc
	rt.proc = nil
	if reason != "manual_restart" {
		rt.reconnectCount++
	}
	name := rt.cfg.Name
	m.mu.Unlock()

	if proc != nil {
		_ = proc.Kill()
		time.Sleep(300 * time.Millisecond)
	}
	m.appendLog(id, "system", "[自愈] "+note)
	if reason != "manual_restart" {
		m.addEvent("warn", "auto_reconnect", id, name, note)
	} else {
		m.addEvent("info", "started", id, name, note)
	}
	m.broadcastRunner(id)
	return m.launchProcess(id, reason != "manual_restart")
}

func (m *Manager) launchProcess(id string, isReconnect bool) error {
	cfg := m.store.GetConfig()
	binary := ""
	if m.spawnProcessFunc == nil || m.isDefaultSpawn() {
		info := DetectCloudflared(cfg.CloudflaredPath)
		if !info.Found {
			m.mu.Lock()
			if rt, ok := m.runners[id]; ok {
				rt.state = StateError
				rt.lastError = "未找到 cloudflared 可执行文件，请在「系统设置」中配置路径或先安装 cloudflared"
			}
			m.mu.Unlock()
			m.appendLog(id, "system", "[错误] 未找到 cloudflared 可执行文件")
			m.broadcastRunner(id)
			return errors.New("未找到 cloudflared 可执行文件，请在系统设置中指定路径")
		}
		binary = info.Path
	}

	m.mu.Lock()
	rt, ok := m.runners[id]
	if !ok {
		m.mu.Unlock()
		return errors.New("实例不存在")
	}
	if rt.proc != nil {
		m.mu.Unlock()
		return nil
	}
	port := rt.cfg.MetricsPort
	if port <= 0 {
		var err error
		port, err = pickFreePort()
		if err != nil {
			m.mu.Unlock()
			return err
		}
	}
	rt.metricsPort = port
	rt.state = StateStarting
	rt.ready = false
	rt.haConnections = 0
	rt.consecutiveHealthFails = 0
	rt.lastError = ""
	rt.gen++
	gen := rt.gen
	rcCopy := rt.cfg
	m.mu.Unlock()

	proc, err := m.spawnProcessFunc(m.rootCtx, binary, rcCopy, port, func(stream, line string) {
		m.appendLog(id, stream, line)
	})
	if err != nil {
		m.mu.Lock()
		if rt2, ok := m.runners[id]; ok && rt2.gen == gen {
			rt2.state = StateError
			rt2.lastError = err.Error()
		}
		m.mu.Unlock()
		m.appendLog(id, "system", "[错误] 启动 cloudflared 失败: "+err.Error())
		m.broadcastRunner(id)
		return err
	}

	now := time.Now()
	m.mu.Lock()
	if rt2, ok := m.runners[id]; ok && rt2.gen == gen {
		rt2.proc = proc
		rt2.startedAt = &now
	} else {
		m.mu.Unlock()
		_ = proc.Kill()
		return nil
	}
	m.mu.Unlock()

	msg := fmt.Sprintf("隧道进程已启动 (PID=%d, metrics=127.0.0.1:%d, protocol=%s)", proc.PID(), port, rcCopy.Protocol)
	m.appendLog(id, "system", "[系统] "+msg)
	if !isReconnect {
		m.addEvent("info", "started", id, rcCopy.Name, msg)
	}
	m.broadcastRunner(id)

	go m.watchProcess(id, gen, proc)
	return nil
}

func (m *Manager) isDefaultSpawn() bool {
	// Compare via nil/default helper isn't possible on funcs directly; detect by checking if default was replaced.
	// We check binary resolution inside defaultSpawnProcess as well, so only pre-validate when needed.
	return false
}

func (m *Manager) watchProcess(id string, gen uint64, proc processHandle) {
	err := proc.Wait()

	m.mu.Lock()
	rt, ok := m.runners[id]
	if !ok || rt.gen != gen {
		// Stale exit (already stopped or restarted)
		m.mu.Unlock()
		return
	}
	rt.proc = nil
	rt.ready = false
	rt.haConnections = 0
	rt.startedAt = nil
	desired := rt.desiredRunning
	online := m.netStatus.Online
	name := rt.cfg.Name
	if err != nil {
		rt.lastError = err.Error()
	}

	if !desired {
		rt.state = StateStopped
		m.mu.Unlock()
		m.broadcastRunner(id)
		return
	}

	hc := m.store.GetConfig().Health
	if !hc.Enabled {
		rt.state = StateError
		m.mu.Unlock()
		m.appendLog(id, "system", "[警告] 进程异常退出（自动重连已关闭）")
		m.addEvent("error", "process_exit", id, name, "进程异常退出（自动重连已关闭）")
		m.broadcastRunner(id)
		return
	}

	if !online {
		rt.state = StateOffline
		rt.nextRetryAt = nil
		rt.lastError = "进程退出（当前处于断网状态），等待网络恢复后自动重连"
		m.mu.Unlock()
		m.appendLog(id, "system", "[自愈] 进程退出（当前断网），将在网络恢复后自动重连")
		m.addEvent("warn", "process_exit", id, name, "断网期间进程退出，等待网络恢复后自动重连")
		m.broadcastRunner(id)
		return
	}

	// Calculate exponential backoff
	delaySec := hc.ReconnectBackoffSec
	for i := 0; i < rt.backoffStep && delaySec < hc.MaxBackoffSec; i++ {
		delaySec *= 2
	}
	if delaySec > hc.MaxBackoffSec {
		delaySec = hc.MaxBackoffSec
	}
	rt.backoffStep++
	next := time.Now().Add(time.Duration(delaySec) * time.Second)
	rt.nextRetryAt = &next
	rt.state = StateReconnecting
	rt.reconnectCount++
	m.mu.Unlock()

	msg := fmt.Sprintf("进程意外退出，将在 %d 秒后自动重连", delaySec)
	m.appendLog(id, "system", "[自愈] "+msg)
	m.addEvent("warn", "process_exit", id, name, msg)
	m.broadcastRunner(id)
}

func (m *Manager) supervisorLoop() {
	for {
		interval := m.store.GetConfig().Health.CheckIntervalSec
		if interval < 2 {
			interval = 2
		}
		select {
		case <-m.rootCtx.Done():
			return
		case <-time.After(time.Duration(interval) * time.Second):
			m.RunHealthCheckTick()
		}
	}
}

// RunHealthCheckTick executes one full cycle of network check + runner health check & recovery.
// Exported so tests and manual "立即体检" triggers can run it deterministically.
func (m *Manager) RunHealthCheckTick() {
	transition := m.checkNetworkOnce(false)
	hc := m.store.GetConfig().Health

	switch transition {
	case "went_offline":
		m.handleNetworkOffline()
		return
	case "restored":
		if hc.Enabled && hc.AutoReconnectOnNetRestore {
			m.handleNetworkRestored(hc)
		}
		return
	}

	if !m.GetNetworkStatus().Online {
		return
	}

	m.checkRunnersHealth(hc)
}

// checkNetworkOnce probes network connectivity and returns "", "went_offline", or "restored".
func (m *Manager) checkNetworkOnce(initial bool) string {
	hc := m.store.GetConfig().Health
	res := m.probeNetworkFunc(m.rootCtx, hc.ProbeTargets)
	now := time.Now()

	m.mu.Lock()
	prevOnline := m.netStatus.Online
	m.netStatus.CheckedAt = now
	m.netStatus.LatencyMs = res.LatencyMs
	m.netStatus.ActiveTarget = res.Target
	m.netStatus.Error = res.Err

	transition := ""
	if res.Online {
		m.netStatus.Online = true
		m.netStatus.ConsecutiveFails = 0
		m.netStatus.LastOnlineAt = &now
		if !initial && !prevOnline {
			transition = "restored"
		}
	} else {
		m.netStatus.Online = false
		m.netStatus.ConsecutiveFails++
		if prevOnline || m.netStatus.LastOfflineAt == nil {
			m.netStatus.LastOfflineAt = &now
		}
		if !initial && prevOnline {
			transition = "went_offline"
		}
	}
	netSnap := m.netStatus
	m.mu.Unlock()

	m.broadcast("network_status", netSnap)

	if transition == "went_offline" {
		m.addEvent("warn", "network_offline", "", "", "检测到网络已断开，监控已进入等待恢复模式")
	} else if transition == "restored" {
		m.addEvent("success", "network_restored", "", "", fmt.Sprintf("检测到网络已恢复（%s, %dms），正在检查并重连隧道", res.Target, res.LatencyMs))
	}
	return transition
}

func (m *Manager) handleNetworkOffline() {
	m.mu.Lock()
	affected := make([]string, 0)
	for id, rt := range m.runners {
		if rt.desiredRunning {
			rt.state = StateOffline
			rt.ready = false
			rt.haConnections = 0
			rt.lastError = "网络已断开，等待网络恢复后自动重连"
			affected = append(affected, id)
		}
	}
	m.mu.Unlock()

	for _, id := range affected {
		m.appendLog(id, "system", "[自愈] 检测到系统断网，暂停重启并等待网络恢复")
		m.broadcastRunner(id)
	}
}

func (m *Manager) handleNetworkRestored(hc store.HealthConfig) {
	m.mu.Lock()
	toStartNow := make([]string, 0)
	toVerifyRunning := make([]string, 0)
	for id, rt := range m.runners {
		if !rt.desiredRunning {
			continue
		}
		if rt.proc == nil {
			rt.backoffStep = 0
			rt.nextRetryAt = nil
			rt.reconnectCount++
			toStartNow = append(toStartNow, id)
		} else if !rt.restoring {
			rt.restoring = true
			toVerifyRunning = append(toVerifyRunning, id)
		}
	}
	m.mu.Unlock()

	for _, id := range toStartNow {
		m.appendLog(id, "system", "[自愈] 网络已恢复，立即重新拉起 cloudflared 隧道")
		m.addEvent("info", "auto_reconnect", id, "", "网络恢复，立即自动启动隧道")
		_ = m.launchProcess(id, true)
	}

	for _, id := range toVerifyRunning {
		go m.verifyOrRestartAfterRestore(id, time.Duration(hc.NetRestoreWaitSec)*time.Second)
	}
}

// verifyOrRestartAfterRestore waits briefly after network restoration for cloudflared to
// self-recover; if /ready is still unhealthy (stale socket), forces a clean process restart.
func (m *Manager) verifyOrRestartAfterRestore(id string, waitDur time.Duration) {
	defer func() {
		m.mu.Lock()
		if rt, ok := m.runners[id]; ok {
			rt.restoring = false
		}
		m.mu.Unlock()
	}()

	m.appendLog(id, "system", fmt.Sprintf("[自愈] 网络已恢复，等待最多 %ds 验证隧道连接是否自动恢复...", int(waitDur.Seconds())))
	deadline := time.Now().Add(waitDur)
	for {
		m.mu.RLock()
		rt, ok := m.runners[id]
		if !ok || !rt.desiredRunning || rt.proc == nil {
			m.mu.RUnlock()
			return
		}
		port := rt.metricsPort
		m.mu.RUnlock()

		res := m.probeHealthFunc(m.rootCtx, port)
		if res.Ready && res.HAConnections > 0 {
			now := time.Now()
			m.mu.Lock()
			if rt2, ok := m.runners[id]; ok {
				rt2.ready = true
				rt2.haConnections = res.HAConnections
				rt2.consecutiveHealthFails = 0
				rt2.state = StateHealthy
				rt2.lastHealthyAt = &now
				rt2.lastError = ""
			}
			m.mu.Unlock()
			m.appendLog(id, "system", fmt.Sprintf("[自愈] 隧道在网络恢复后已自动恢复健康（活跃连接: %d）", res.HAConnections))
			m.addEvent("success", "health_recovered", id, "", fmt.Sprintf("断网恢复后隧道已恢复健康（%d 条连接）", res.HAConnections))
			m.broadcastRunner(id)
			return
		}

		if time.Now().After(deadline) {
			break
		}
		select {
		case <-m.rootCtx.Done():
			return
		case <-time.After(1500 * time.Millisecond):
		}
	}

	// Still not ready after network restoration -> force clean restart!
	_ = m.restartInternal(id, "net_restore_stale", "断网恢复后隧道连接未恢复（可能存在僵死连接），正在自动重启重连...")
}

func (m *Manager) checkRunnersHealth(hc store.HealthConfig) {
	type checkTarget struct {
		id         string
		port       int
		hasProc    bool
		pastGrace  bool
		retryReady bool
	}

	now := time.Now()
	m.mu.RLock()
	targets := make([]checkTarget, 0, len(m.runners))
	for id, rt := range m.runners {
		if !rt.desiredRunning {
			continue
		}
		pastGrace := true
		if rt.startedAt != nil && now.Sub(*rt.startedAt) < time.Duration(hc.StartupGraceSec)*time.Second {
			pastGrace = false
		}
		retryReady := rt.proc == nil && (rt.nextRetryAt == nil || !now.Before(*rt.nextRetryAt))
		targets = append(targets, checkTarget{
			id:         id,
			port:       rt.metricsPort,
			hasProc:    rt.proc != nil,
			pastGrace:  pastGrace,
			retryReady: retryReady,
		})
	}
	m.mu.RUnlock()

	for _, t := range targets {
		if !t.hasProc {
			if hc.Enabled && t.retryReady {
				_ = m.launchProcess(t.id, true)
			}
			continue
		}

		res := m.probeHealthFunc(m.rootCtx, t.port)

		m.mu.Lock()
		rt, ok := m.runners[t.id]
		if !ok || !rt.desiredRunning || rt.proc == nil {
			m.mu.Unlock()
			continue
		}

		if res.Ready {
			wasUnhealthy := rt.state != StateHealthy
			rt.ready = true
			rt.haConnections = res.HAConnections
			rt.consecutiveHealthFails = 0
			rt.backoffStep = 0
			rt.lastError = ""
			rt.lastHealthyAt = &now
			if res.HAConnections > 0 {
				rt.state = StateHealthy
			} else {
				rt.state = StateDegraded
			}
			name := rt.cfg.Name
			m.mu.Unlock()

			if wasUnhealthy && res.HAConnections > 0 {
				m.addEvent("success", "health_recovered", t.id, name, fmt.Sprintf("隧道已就绪（活跃连接数: %d）", res.HAConnections))
			}
			m.broadcastRunner(t.id)
			continue
		}

		// Not ready
		rt.ready = false
		rt.haConnections = res.HAConnections
		if !t.pastGrace {
			rt.state = StateStarting
			m.mu.Unlock()
			m.broadcastRunner(t.id)
			continue
		}

		rt.consecutiveHealthFails++
		rt.state = StateDegraded
		if res.Err != "" {
			rt.lastError = res.Err
		} else {
			rt.lastError = "隧道 /ready 健康检查未通过"
		}
		fails := rt.consecutiveHealthFails
		shouldRestart := hc.Enabled && fails >= hc.FailureThreshold
		m.mu.Unlock()

		m.broadcastRunner(t.id)
		if shouldRestart {
			_ = m.restartInternal(t.id, "health_check_failed", fmt.Sprintf("健康检查连续失败 %d 次，正在自动重启重连...", fails))
		}
	}
}

func (m *Manager) defaultHealthProbe(ctx context.Context, metricsPort int) HealthProbeResult {
	if metricsPort <= 0 {
		return HealthProbeResult{Ready: false, Err: "metrics 端口未分配"}
	}
	base := fmt.Sprintf("http://127.0.0.1:%d", metricsPort)

	// 1. Check /ready
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, base+"/ready", nil)
	if err != nil {
		return HealthProbeResult{Ready: false, Err: err.Error()}
	}
	resp, err := m.httpClient.Do(req)
	if err != nil {
		return HealthProbeResult{Ready: false, Err: "无法访问本地健康端口: " + err.Error()}
	}
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
	_ = resp.Body.Close()

	ready := resp.StatusCode == http.StatusOK
	ha := 0

	// 2. Scrape /metrics for cloudflared_tunnel_ha_connections
	mReq, err := http.NewRequestWithContext(ctx, http.MethodGet, base+"/metrics", nil)
	if err == nil {
		if mResp, err2 := m.httpClient.Do(mReq); err2 == nil {
			ha = parseHAConnections(mResp.Body)
			_ = mResp.Body.Close()
		}
	}

	if !ready {
		return HealthProbeResult{
			Ready:         false,
			HAConnections: ha,
			Err:           fmt.Sprintf("/ready 返回 HTTP %d（活跃连接: %d）", resp.StatusCode, ha),
		}
	}
	return HealthProbeResult{
		Ready:         true,
		HAConnections: ha,
	}
}

func parseHAConnections(r io.Reader) int {
	sc := bufio.NewScanner(io.LimitReader(r, 1<<20))
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if strings.HasPrefix(line, "cloudflared_tunnel_ha_connections") {
			fields := strings.Fields(line)
			if len(fields) >= 2 {
				if v, err := strconv.ParseFloat(fields[len(fields)-1], 64); err == nil {
					return int(v)
				}
			}
		}
	}
	return 0
}

func (m *Manager) defaultSpawnProcess(ctx context.Context, binary string, cfg store.LocalRunnerConfig, metricsPort int, onLine func(stream, line string)) (processHandle, error) {
	if binary == "" {
		info := DetectCloudflared(m.store.GetConfig().CloudflaredPath, m.store.DataDir())
		if !info.Found {
			return nil, errors.New("未找到 cloudflared 可执行文件，请在「系统设置」或本页点击一键下载 cloudflared")
		}
		binary = info.Path
	}

	args := []string{
		"tunnel",
		"--metrics", fmt.Sprintf("127.0.0.1:%d", metricsPort),
		"--no-autoupdate",
	}
	if cfg.Protocol != "" && cfg.Protocol != "auto" {
		args = append(args, "--protocol", cfg.Protocol)
	}
	for _, a := range cfg.ExtraArgs {
		if trimmed := strings.TrimSpace(a); trimmed != "" {
			args = append(args, trimmed)
		}
	}
	args = append(args, "run", "--token", cfg.Token)

	cmd := exec.CommandContext(ctx, binary, args...)
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return nil, err
	}
	stderr, err := cmd.StderrPipe()
	if err != nil {
		return nil, err
	}
	if err := cmd.Start(); err != nil {
		return nil, err
	}

	pipeReader := func(stream string, r io.Reader) {
		sc := bufio.NewScanner(r)
		buf := make([]byte, 0, 64*1024)
		sc.Buffer(buf, 512*1024)
		for sc.Scan() {
			onLine(stream, sc.Text())
		}
	}
	go pipeReader("stdout", stdout)
	go pipeReader("stderr", stderr)

	return &osProcessHandle{cmd: cmd}, nil
}

func pickFreePort() (int, error) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return 0, err
	}
	defer ln.Close()
	return ln.Addr().(*net.TCPAddr).Port, nil
}

// DetectCloudflared locates cloudflared binary and checks its version.
func DetectCloudflared(customPath string, dataDirs ...string) CloudflaredInfo {
	spec := CurrentPlatformSpec()
	candidates := make([]string, 0, 8)
	if trimmed := strings.TrimSpace(customPath); trimmed != "" {
		candidates = append(candidates, trimmed)
	}
	for _, d := range dataDirs {
		if strings.TrimSpace(d) != "" {
			candidates = append(candidates, filepath.Join(d, "bin", spec.BinaryName))
		}
	}
	if exe, err := os.Executable(); err == nil {
		candidates = append(candidates, filepath.Join(filepath.Dir(exe), spec.BinaryName))
	}
	if p, err := exec.LookPath("cloudflared"); err == nil {
		candidates = append(candidates, p)
	}
	if runtime.GOOS == "windows" {
		candidates = append(candidates,
			"cloudflared.exe",
			`C:\Program Files (x86)\cloudflared\cloudflared.exe`,
			`C:\Program Files\cloudflared\cloudflared.exe`,
		)
	} else {
		candidates = append(candidates, "/usr/local/bin/cloudflared", "/usr/bin/cloudflared")
	}

	for _, c := range candidates {
		if c == "" {
			continue
		}
		if _, err := os.Stat(c); err != nil {
			continue
		}
		ctx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
		out, err := exec.CommandContext(ctx, c, "--version").CombinedOutput()
		cancel()
		if err != nil {
			return CloudflaredInfo{Found: true, Path: c, Error: err.Error(), Platform: spec}
		}
		return CloudflaredInfo{
			Found:    true,
			Path:     c,
			Version:  strings.TrimSpace(string(out)),
			Platform: spec,
		}
	}

	return CloudflaredInfo{
		Found:    false,
		Platform: spec,
		Error:    fmt.Sprintf("未检测到 cloudflared（当前平台 %s/%s），可点击一键自动下载或在设置中指定路径", spec.OS, spec.Arch),
	}
}
