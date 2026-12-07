package main

import (
	"context"
	"flag"
	"fmt"
	"log"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"time"

	"cf-panel/internal/cloudflare"
	"cf-panel/internal/runner"
	"cf-panel/internal/server"
	"cf-panel/internal/store"
)

func listenWithFallback(addr string, explicit bool) (net.Listener, error) {
	ln, err := net.Listen("tcp", addr)
	if err == nil {
		return ln, nil
	}
	if explicit {
		return nil, fmt.Errorf("无法监听 %s: %w（提示：Windows 开启 Hyper-V/WSL2/Docker 时可能保留了部分端口，请换一个端口如 -addr 127.0.0.1:28787）", addr, err)
	}

	// Default port blocked/occupied (common with Windows Hyper-V excluded port ranges): try fallback ports
	fallbacks := []string{
		"127.0.0.1:28787",
		"127.0.0.1:38787",
		"127.0.0.1:48787",
		"127.0.0.1:0",
	}
	for _, fb := range fallbacks {
		if fb == addr {
			continue
		}
		if ln2, err2 := net.Listen("tcp", fb); err2 == nil {
			log.Printf("默认地址 %s 不可用 (%v)，已自动切换至 %s", addr, err, ln2.Addr().String())
			return ln2, nil
		}
	}
	return nil, err
}

func envOrDefault(key, def string) string {
	if v := strings.TrimSpace(os.Getenv(key)); v != "" {
		return v
	}
	return def
}

func bootstrapFromEnv(st *store.Store) {
	// 1. Optional headless admin credentials via CF_PANEL_USER / CF_PANEL_PASS
	if envPass := os.Getenv("CF_PANEL_PASS"); envPass != "" {
		auth := st.GetAuthConfig()
		if auth.PasswordHash == "" {
			envUser := envOrDefault("CF_PANEL_USER", "admin")
			if hash, err := server.HashPassword(envPass); err == nil {
				_, _ = st.UpdateAuthConfig(store.AuthConfig{
					Enabled:       true,
					Username:      envUser,
					PasswordHash:  hash,
					SessionSecret: store.NewSecret(32),
				})
				log.Printf("已通过环境变量初始化管理员账号: %s", envUser)
			}
		}
	}

	// 2. Optional Cloudflare API Token & Account ID via CF_API_TOKEN / CF_ACCOUNT_ID
	if apiToken := strings.TrimSpace(os.Getenv("CF_API_TOKEN")); apiToken != "" {
		profileName := envOrDefault("CF_PROFILE_NAME", "默认账号 (ENV)")
		accountID := strings.TrimSpace(os.Getenv("CF_ACCOUNT_ID"))
		accountName := ""

		// Preserve previously discovered AccountID if env omitted it
		if accountID == "" {
			for _, p := range st.GetConfig().Profiles {
				if p.ID == "env-default" && p.APIToken == apiToken && p.AccountID != "" {
					accountID = p.AccountID
					accountName = p.AccountName
					break
				}
			}
		}

		// Auto-discover Account ID on boot if still empty
		if accountID == "" {
			ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
			accs, _, _ := cloudflare.NewClient(apiToken).DiscoverAccounts(ctx)
			cancel()
			if len(accs) > 0 {
				accountID = accs[0].ID
				accountName = accs[0].Name
			}
		}

		if saved, err := st.UpsertProfile(store.Profile{
			ID:          "env-default",
			Name:        profileName,
			APIToken:    apiToken,
			AccountID:   accountID,
			AccountName: accountName,
		}); err == nil {
			_ = st.SetActiveProfile(saved.ID)
			log.Printf("已通过环境变量加载 Cloudflare API 账号: %s (AccountID=%s)", saved.Name, saved.AccountID)
		}
	}

	// 3. Optional headless local cloudflared tunnel via CF_TUNNEL_TOKEN
	if tunnelToken := strings.TrimSpace(os.Getenv("CF_TUNNEL_TOKEN")); tunnelToken != "" {
		tunnelName := envOrDefault("CF_TUNNEL_NAME", "默认隧道 (ENV)")
		protocol := envOrDefault("CF_TUNNEL_PROTOCOL", "http2")
		if _, err := st.UpsertRunner(store.LocalRunnerConfig{
			ID:        "env-tunnel",
			Name:      tunnelName,
			Token:     tunnelToken,
			Protocol:  protocol,
			AutoStart: true,
		}); err == nil {
			log.Printf("已通过环境变量注册开机自启本机隧道: %s (protocol=%s)", tunnelName, protocol)
		}
	}
}

func main() {
	defaultAddr := envOrDefault("CF_PANEL_ADDR", "127.0.0.1:18787")
	defaultData := envOrDefault("CF_PANEL_DATA", "./data")
	addr := flag.String("addr", defaultAddr, "HTTP listen address (e.g. 127.0.0.1:18787 or 0.0.0.0:18787)")
	dataDir := flag.String("data", defaultData, "Directory for storing local configuration")
	resetPwd := flag.Bool("reset-password", false, "Reset admin password so you can set a new one via web UI")
	showVersion := flag.Bool("version", false, "Print version and platform info")
	flag.Parse()

	if *showVersion {
		fmt.Printf("cf-panel (%s/%s)\n", runtime.GOOS, runtime.GOARCH)
		return
	}

	explicitAddr := strings.TrimSpace(os.Getenv("CF_PANEL_ADDR")) != ""
	flag.Visit(func(f *flag.Flag) {
		if f.Name == "addr" {
			explicitAddr = true
		}
	})

	absData, err := filepath.Abs(*dataDir)
	if err != nil {
		absData = *dataDir
	}

	st, err := store.New(absData)
	if err != nil {
		log.Fatalf("初始化配置存储失败: %v", err)
	}
	defer st.Close()

	if *resetPwd {
		auth := st.GetAuthConfig()
		auth.Enabled = true
		auth.PasswordHash = ""
		auth.SessionSecret = store.NewSecret(32)
		if _, err := st.UpdateAuthConfig(auth); err != nil {
			log.Fatalf("重置密码失败: %v", err)
		}
		fmt.Println("已重置管理员密码，启动后打开网页即可重新设置。")
		return
	}

	bootstrapFromEnv(st)

	ln, err := listenWithFallback(*addr, explicitAddr)
	if err != nil {
		log.Fatalf("HTTP 服务启动失败: %v", err)
	}

	mgr := runner.NewManager(st)
	mgr.Start()

	srv := server.New(st, mgr, newStaticHandler())
	httpServer := &http.Server{
		Handler:           srv.Handler(),
		ReadHeaderTimeout: 10 * time.Second,
	}

	actualAddr := ln.Addr().String()
	displayAddr := actualAddr
	if strings.HasPrefix(displayAddr, ":") || strings.HasPrefix(displayAddr, "[::]:") || strings.HasPrefix(displayAddr, "0.0.0.0:") {
		_, port, _ := net.SplitHostPort(actualAddr)
		displayAddr = "http://127.0.0.1:" + port
	} else {
		displayAddr = "http://" + displayAddr
	}

	fmt.Printf("\n  CF-Panel (Cloudflare Tunnel & DNS 管理面板) 已启动\n")
	fmt.Printf("  访问地址: %s\n", displayAddr)
	fmt.Printf("  监听地址: %s\n", actualAddr)
	fmt.Printf("  数据库:   %s (AES-256-GCM 加密, 密钥来源: %s)\n\n", st.DBPath(), st.KeySource())

	go func() {
		if err := httpServer.Serve(ln); err != nil && err != http.ErrServerClosed {
			log.Fatalf("HTTP 服务运行异常: %v", err)
		}
	}()

	sigCh := make(chan os.Signal, 1)
	signal.Notify(sigCh, os.Interrupt, syscall.SIGTERM)
	<-sigCh

	log.Println("正在关闭 CF-Panel 并清理本机 cloudflared 进程...")
	mgr.Shutdown()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	_ = httpServer.Shutdown(ctx)
	log.Println("已安全退出")
}
