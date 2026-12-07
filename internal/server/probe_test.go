package server

import (
	"context"
	"errors"
	"strings"
	"testing"
)

func TestProbeServiceValidationAndBuiltin(t *testing.T) {
	res := probeService(context.Background(), "", false)
	if res.Reachable {
		t.Fatal("empty service should not be reachable")
	}

	res = probeService(context.Background(), "http_status:404", false)
	if !res.Reachable || res.Protocol != "builtin" {
		t.Fatalf("expected builtin reachable, got %+v", res)
	}

	res = probeService(context.Background(), "tcp://127.0.0.1", false)
	if res.Reachable || !strings.Contains(res.Message, "端口") {
		t.Fatalf("expected missing port error, got %+v", res)
	}

	msg, isTLS := friendlyProbeError(errors.New("tls: failed to verify certificate: x509: certificate signed by unknown authority"))
	if !isTLS || !strings.Contains(msg, "忽略TLS") {
		t.Fatalf("expected TLS hint, got msg=%q isTLS=%v", msg, isTLS)
	}

	msg, isTLS = friendlyProbeError(errors.New("dial tcp 127.0.0.1:9999: connect: connection refused"))
	if isTLS || !strings.Contains(msg, "拒绝连接") {
		t.Fatalf("expected connection refused hint, got msg=%q", msg)
	}
}
