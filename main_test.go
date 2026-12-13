package main

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"syscall"
	"testing"
	"time"
)

func TestServerDeadlines(t *testing.T) {
	const source = "https://example.invalid"
	server, err := newServer(source)
	if err != nil {
		t.Fatalf("newServer(%q) failed: %v", source, err)
	}
	for _, tt := range []struct {
		name      string
		got, want time.Duration
	}{
		{"read header", server.ReadHeaderTimeout, 5 * time.Second},
		{"read", server.ReadTimeout, 10 * time.Second},
		{"write", server.WriteTimeout, 35 * time.Second},
		{"idle", server.IdleTimeout, time.Minute},
	} {
		if tt.got != tt.want {
			t.Errorf("newServer(%q) %s timeout = %v, want %v", source, tt.name, tt.got, tt.want)
		}
	}
}

func TestServeDrainsRequests(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	draining := make(chan struct{})
	feed := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		cancel()
		select {
		case <-draining:
		case <-time.After(3 * time.Second):
			t.Error("serve did not start shutdown")
		}
		if _, err := io.WriteString(w, `{"Data":[]}`); err != nil {
			t.Errorf("write feed: %v", err)
		}
	}))
	defer feed.Close()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	server, err := newServer(feed.URL)
	if err != nil {
		t.Fatal(err)
	}
	server.RegisterOnShutdown(func() { close(draining) })
	finished := make(chan struct{})
	handler := server.Handler
	server.Handler = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		defer close(finished)
		handler.ServeHTTP(w, r)
	})

	clientDone := make(chan struct{})
	go func() {
		defer close(clientDone)
		defer cancel()
		client := &http.Client{Timeout: 5 * time.Second}
		resp, err := client.Get("http://" + listener.Addr().String() + "/covid/summary")
		if err != nil {
			t.Errorf("serve(in-flight summary) failed: %v", err)
			return
		}
		body, err := io.ReadAll(resp.Body)
		if closeErr := resp.Body.Close(); closeErr != nil {
			t.Errorf("close response: %v", closeErr)
		}
		if err != nil || resp.StatusCode != 200 || !json.Valid(body) {
			t.Errorf("serve(in-flight summary) = %d %q, %v, want 200 with complete JSON", resp.StatusCode, body, err)
		}
	}()

	if err := serve(ctx, server, listener); err != nil {
		t.Errorf("serve(shutdown) failed: %v", err)
	}
	select {
	case <-finished:
	default:
		t.Error("serve(shutdown) returned before the summary handler finished")
	}
	<-clientDone
}

func TestServePanic(t *testing.T) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	server := &http.Server{
		BaseContext: func(net.Listener) context.Context { panic("private detail") },
	}
	if err := serve(t.Context(), server, listener); err == nil || strings.Contains(err.Error(), "private") {
		t.Errorf("serve(panicking server) error = %v, want a sanitized failure", err)
	}
}

func TestServeListenerFailure(t *testing.T) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	if err := listener.Close(); err != nil {
		t.Fatal(err)
	}
	server, err := newServer("https://example.invalid")
	if err != nil {
		t.Fatal(err)
	}
	if err := serve(t.Context(), server, listener); err == nil {
		t.Error("serve(closed listener) succeeded, want error")
	}
}

func TestRunOccupiedPort(t *testing.T) {
	t.Chdir(t.TempDir())
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := listener.Close(); err != nil {
			t.Errorf("close occupied port: %v", err)
		}
	}()
	_, port, err := net.SplitHostPort(listener.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("HOST", "127.0.0.1")
	t.Setenv("PORT", port)
	t.Setenv("COVID_URL", "https://example.invalid")
	ctx, cancel := context.WithTimeout(t.Context(), time.Second)
	defer cancel()
	if err := run(ctx); !errors.Is(err, syscall.EADDRINUSE) {
		t.Errorf("run(occupied port %s) error = %v, want address in use", port, err)
	}
}

func TestRunInvalidConfig(t *testing.T) {
	t.Chdir(t.TempDir())
	tests := []struct{ name, port, source, reason string }{
		{"invalid port", "false", "https://example.invalid", "PORT"},
		{"invalid source", "8080", "https://user:secret@example.invalid", "COVID_URL"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Setenv("HOST", "127.0.0.1")
			t.Setenv("PORT", tt.port)
			t.Setenv("COVID_URL", tt.source)
			ctx, cancel := context.WithTimeout(t.Context(), time.Second)
			defer cancel()
			if err := run(ctx); err == nil || !strings.Contains(err.Error(), tt.reason) || strings.Contains(err.Error(), "secret") {
				t.Errorf("run(%s) error = %v, want sanitized %s failure", tt.name, err, tt.reason)
			}
		})
	}
}
