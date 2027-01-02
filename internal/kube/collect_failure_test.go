package kube

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestClassifyKubectlFailure(t *testing.T) {
	tests := []struct {
		name   string
		stderr string
		want   string
	}{
		{
			name:   "context not found",
			stderr: `error: context "prod-secret-cluster" does not exist`,
			want:   "context not found",
		},
		{
			name:   "resource not found",
			stderr: `Error from server (NotFound): services "secret-svc" not found`,
			want:   "not found",
		},
		{
			name:   "forbidden",
			stderr: `Error from server (Forbidden): pods is forbidden: User "alice" cannot list resource "pods" in API group ""`,
			want:   "forbidden",
		},
		{
			name:   "unauthorized",
			stderr: `error: You must be logged in to the server (Unauthorized)`,
			want:   "unauthorized or expired",
		},
		{
			name:   "expired token",
			stderr: `Unable to connect to the server: token has expired`,
			want:   "unauthorized or expired",
		},
		{
			name:   "timeout",
			stderr: `Unable to connect to the server: net/http: request canceled (Client.Timeout exceeded while awaiting headers)`,
			want:   "timeout",
		},
		{
			name:   "unreachable",
			stderr: `Unable to connect to the server: dial tcp 10.0.0.1:6443: connect: connection refused`,
			want:   "unreachable",
		},
		{
			name:   "other",
			stderr: `some unexpected error from https://secret.internal.example`,
			want:   "other",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := classifyKubectlFailure(tt.stderr); got != tt.want {
				t.Errorf("classifyKubectlFailure() = %q, want %q", got, tt.want)
			}
		})
	}
}

func TestCollectFailureReasons(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("shell script stub kubectl requires POSIX sh")
	}

	dir := t.TempDir()
	script := `#!/bin/sh
case "$MODE" in
  context_not_found)
    echo 'error: context "private-ctx" does not exist' >&2
    exit 1
    ;;
  not_found)
    echo 'Error from server (NotFound): services "private-svc" not found' >&2
    exit 1
    ;;
  forbidden)
    echo 'Error from server (Forbidden): User "private-user" cannot get resource "services"' >&2
    exit 1
    ;;
  unauthorized)
    echo 'error: You must be logged in to the server (Unauthorized) https://private.example' >&2
    exit 1
    ;;
  unreachable)
    echo 'Unable to connect to the server: dial tcp 10.0.0.1:6443: connection refused' >&2
    exit 1
    ;;
  timeout)
    echo 'Unable to connect to the server: context deadline exceeded' >&2
    exit 1
    ;;
  other)
    echo 'unexpected failure at https://private.example for private-user' >&2
    exit 1
    ;;
  too_large)
    dd if=/dev/zero bs=1048576 count=33 2>/dev/null
    exit 0
    ;;
  *)
    exit 1
    ;;
esac
`
	if err := os.WriteFile(filepath.Join(dir, "kubectl"), []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))

	tests := []struct {
		mode string
		want string
	}{
		{mode: "context_not_found", want: "context not found"},
		{mode: "not_found", want: "not found"},
		{mode: "forbidden", want: "forbidden"},
		{mode: "unauthorized", want: "unauthorized or expired"},
		{mode: "unreachable", want: "unreachable"},
		{mode: "timeout", want: "timeout"},
		{mode: "too_large", want: "response too large"},
		{mode: "other", want: "other"},
	}

	for _, tt := range tests {
		t.Run(tt.mode, func(t *testing.T) {
			t.Setenv("MODE", tt.mode)
			_, err := Collect(t.Context(), "lab", "sample/cart", CollectOptions{})
			if err == nil {
				t.Fatalf("Collect() error = nil, want reason %q", tt.want)
			}
			msg := err.Error()
			if !strings.Contains(msg, tt.want) {
				t.Errorf("Collect() error = %q, want substring %q", msg, tt.want)
			}
			for _, secret := range []string{"private-ctx", "private-svc", "private-user", "private.example", "10.0.0.1"} {
				if strings.Contains(msg, secret) {
					t.Errorf("Collect() error leaked %q: %q", secret, msg)
				}
			}
		})
	}
}
