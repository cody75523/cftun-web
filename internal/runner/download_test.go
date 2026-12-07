package runner

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"testing"
)

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestResolvePlatformSpec(t *testing.T) {
	cases := []struct {
		goos, goarch string
		wantAsset    string
		wantTarGz    bool
	}{
		{"windows", "amd64", "cloudflared-windows-amd64.exe", false},
		{"windows", "arm64", "cloudflared-windows-amd64.exe", false},
		{"linux", "amd64", "cloudflared-linux-amd64", false},
		{"linux", "arm64", "cloudflared-linux-arm64", false},
		{"linux", "arm", "cloudflared-linux-armhf", false},
		{"darwin", "arm64", "cloudflared-darwin-arm64.tgz", true},
		{"darwin", "amd64", "cloudflared-darwin-amd64.tgz", true},
	}
	for _, tc := range cases {
		spec, err := ResolvePlatformSpec(tc.goos, tc.goarch)
		if err != nil {
			t.Fatalf("%s/%s unexpected err: %v", tc.goos, tc.goarch, err)
		}
		if spec.AssetName != tc.wantAsset || spec.IsTarGz != tc.wantTarGz {
			t.Fatalf("%s/%s got (%s, %v), want (%s, %v)", tc.goos, tc.goarch, spec.AssetName, spec.IsTarGz, tc.wantAsset, tc.wantTarGz)
		}
	}
}

func TestDownloadCloudflaredDirectAndTarGz(t *testing.T) {
	binContent := []byte("fake-cloudflared-binary-payload")

	// 1. Direct binary download
	mockClient := &http.Client{
		Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
			return &http.Response{
				StatusCode: http.StatusOK,
				Body:       io.NopCloser(bytes.NewReader(binContent)),
				Header:     make(http.Header),
			}, nil
		}),
	}

	dir := t.TempDir()
	spec := PlatformSpec{
		OS:          "linux",
		Arch:        "amd64",
		AssetName:   "cloudflared-linux-amd64",
		DownloadURL: "http://mock.local/cloudflared-linux-amd64",
		BinaryName:  "cloudflared",
	}
	gotPath, err := downloadCloudflaredWithClient(context.Background(), mockClient, dir, spec, "")
	if err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(gotPath)
	if err != nil || !bytes.Equal(raw, binContent) {
		t.Fatalf("downloaded content mismatch: err=%v got=%q", err, string(raw))
	}

	// 2. macOS .tgz extraction
	var buf bytes.Buffer
	gzw := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gzw)
	_ = tw.WriteHeader(&tar.Header{Name: "cloudflared", Mode: 0o755, Size: int64(len(binContent)), Typeflag: tar.TypeReg})
	_, _ = tw.Write(binContent)
	_ = tw.Close()
	_ = gzw.Close()

	mockTarClient := &http.Client{
		Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
			return &http.Response{
				StatusCode: http.StatusOK,
				Body:       io.NopCloser(bytes.NewReader(buf.Bytes())),
				Header:     make(http.Header),
			}, nil
		}),
	}

	dir2 := t.TempDir()
	spec2 := PlatformSpec{
		OS:          "darwin",
		Arch:        "arm64",
		AssetName:   "cloudflared-darwin-arm64.tgz",
		DownloadURL: "http://mock.local/cloudflared-darwin-arm64.tgz",
		IsTarGz:     true,
		BinaryName:  "cloudflared",
	}
	gotPath2, err := downloadCloudflaredWithClient(context.Background(), mockTarClient, dir2, spec2, "")
	if err != nil {
		t.Fatal(err)
	}
	if filepath.Base(gotPath2) != "cloudflared" {
		t.Fatalf("unexpected binary name: %s", gotPath2)
	}
	raw2, err := os.ReadFile(gotPath2)
	if err != nil || !bytes.Equal(raw2, binContent) {
		t.Fatalf("extracted content mismatch: err=%v got=%q", err, string(raw2))
	}
}
