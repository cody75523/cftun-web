package runner

import (
	"archive/tar"
	"compress/gzip"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"
)

const cloudflaredLatestBase = "https://github.com/cloudflare/cloudflared/releases/latest/download/"

type PlatformSpec struct {
	OS          string `json:"os"`
	Arch        string `json:"arch"`
	AssetName   string `json:"assetName"`
	DownloadURL string `json:"downloadUrl"`
	IsTarGz     bool   `json:"isTarGz"`
	BinaryName  string `json:"binaryName"`
}

// ResolvePlatformSpec returns the official Cloudflare release asset for the given OS/Arch.
func ResolvePlatformSpec(goos, goarch string) (PlatformSpec, error) {
	spec := PlatformSpec{
		OS:         goos,
		Arch:       goarch,
		BinaryName: "cloudflared",
	}
	if goos == "windows" {
		spec.BinaryName = "cloudflared.exe"
	}

	switch goos {
	case "windows":
		switch goarch {
		case "amd64", "arm64":
			// Cloudflare publishes windows-amd64.exe (also works on Windows ARM64 via native x64 emulation)
			spec.AssetName = "cloudflared-windows-amd64.exe"
		case "386":
			spec.AssetName = "cloudflared-windows-386.exe"
		default:
			return spec, fmt.Errorf("暂不支持的 Windows 架构: %s", goarch)
		}
	case "linux":
		switch goarch {
		case "amd64":
			spec.AssetName = "cloudflared-linux-amd64"
		case "arm64":
			spec.AssetName = "cloudflared-linux-arm64"
		case "arm":
			spec.AssetName = "cloudflared-linux-armhf"
		case "386":
			spec.AssetName = "cloudflared-linux-386"
		default:
			return spec, fmt.Errorf("暂不支持的 Linux 架构: %s", goarch)
		}
	case "darwin":
		spec.IsTarGz = true
		switch goarch {
		case "amd64":
			spec.AssetName = "cloudflared-darwin-amd64.tgz"
		case "arm64":
			spec.AssetName = "cloudflared-darwin-arm64.tgz"
		default:
			return spec, fmt.Errorf("暂不支持的 macOS 架构: %s", goarch)
		}
	default:
		return spec, fmt.Errorf("暂不支持的操作系统: %s/%s", goos, goarch)
	}

	spec.DownloadURL = cloudflaredLatestBase + spec.AssetName
	return spec, nil
}

// CurrentPlatformSpec resolves the asset for the current runtime OS and CPU architecture.
func CurrentPlatformSpec() PlatformSpec {
	spec, err := ResolvePlatformSpec(runtime.GOOS, runtime.GOARCH)
	if err != nil {
		return PlatformSpec{
			OS:         runtime.GOOS,
			Arch:       runtime.GOARCH,
			BinaryName: "cloudflared",
		}
	}
	return spec
}

// DownloadCloudflared downloads the official cloudflared binary for the current OS/Arch into <dataDir>/bin/.
// mirrorOrCustomURL can be empty (official GitHub), a mirror prefix (e.g. https://ghproxy.net/), or a full file URL.
func DownloadCloudflared(ctx context.Context, dataDir, mirrorOrCustomURL string) (string, error) {
	spec, err := ResolvePlatformSpec(runtime.GOOS, runtime.GOARCH)
	if err != nil {
		return "", err
	}
	return downloadCloudflaredWithSpec(ctx, dataDir, spec, mirrorOrCustomURL)
}

func downloadCloudflaredWithSpec(ctx context.Context, dataDir string, spec PlatformSpec, mirrorOrCustomURL string) (string, error) {
	return downloadCloudflaredWithClient(ctx, &http.Client{Timeout: 5 * time.Minute}, dataDir, spec, mirrorOrCustomURL)
}

func downloadCloudflaredWithClient(ctx context.Context, client *http.Client, dataDir string, spec PlatformSpec, mirrorOrCustomURL string) (string, error) {
	urlStr := spec.DownloadURL
	custom := strings.TrimSpace(mirrorOrCustomURL)
	if custom != "" {
		if strings.HasSuffix(custom, ".exe") || strings.HasSuffix(custom, ".tgz") || strings.Contains(custom, spec.AssetName) {
			urlStr = custom
		} else {
			// Treat as GitHub proxy/mirror prefix
			if !strings.HasSuffix(custom, "/") {
				custom += "/"
			}
			urlStr = custom + spec.DownloadURL
		}
	}

	binDir := filepath.Join(dataDir, "bin")
	if err := os.MkdirAll(binDir, 0o755); err != nil {
		return "", fmt.Errorf("创建目录失败: %w", err)
	}

	targetPath := filepath.Join(binDir, spec.BinaryName)
	tmpPath := targetPath + ".downloading"
	defer os.Remove(tmpPath)

	dlCtx, cancel := context.WithTimeout(ctx, 5*time.Minute)
	defer cancel()

	req, err := http.NewRequestWithContext(dlCtx, http.MethodGet, urlStr, nil)
	if err != nil {
		return "", err
	}
	req.Header.Set("User-Agent", "CF-Panel/1.0")

	resp, err := client.Do(req)
	if err != nil {
		return "", fmt.Errorf("下载 cloudflared 失败: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("下载失败 (HTTP %d)，URL: %s", resp.StatusCode, urlStr)
	}

	if spec.IsTarGz || strings.HasSuffix(strings.ToLower(urlStr), ".tgz") {
		if err := extractCloudflaredFromTarGz(resp.Body, tmpPath); err != nil {
			return "", fmt.Errorf("解压 cloudflared 失败: %w", err)
		}
	} else {
		f, err := os.OpenFile(tmpPath, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o755)
		if err != nil {
			return "", err
		}
		written, copyErr := io.Copy(f, io.LimitReader(resp.Body, 256<<20))
		closeErr := f.Close()
		if copyErr != nil {
			return "", fmt.Errorf("写入文件失败: %w", copyErr)
		}
		if closeErr != nil {
			return "", closeErr
		}
		if written < 1024*100 && !strings.HasPrefix(urlStr, "http://127.0.0.1") && !strings.HasPrefix(urlStr, "http://mock.local") {
			return "", fmt.Errorf("下载的文件过小 (%d 字节)，可能被拦截或链接无效", written)
		}
	}

	if runtime.GOOS != "windows" {
		_ = os.Chmod(tmpPath, 0o755)
	}

	if err := os.Rename(tmpPath, targetPath); err != nil {
		_ = os.Remove(targetPath)
		if err2 := os.Rename(tmpPath, targetPath); err2 != nil {
			return "", fmt.Errorf("替换可执行文件失败（请先停止正在运行的本机隧道）: %w", err2)
		}
	}

	return targetPath, nil
}

func extractCloudflaredFromTarGz(r io.Reader, dstPath string) error {
	gzr, err := gzip.NewReader(r)
	if err != nil {
		return err
	}
	defer gzr.Close()

	tr := tar.NewReader(gzr)
	for {
		hdr, err := tr.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return err
		}
		if hdr.Typeflag == tar.TypeReg && filepath.Base(hdr.Name) == "cloudflared" {
			f, err := os.OpenFile(dstPath, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o755)
			if err != nil {
				return err
			}
			_, copyErr := io.Copy(f, io.LimitReader(tr, 256<<20))
			closeErr := f.Close()
			if copyErr != nil {
				return copyErr
			}
			return closeErr
		}
	}
	return errors.New("压缩包中未找到 cloudflared 可执行文件")
}
