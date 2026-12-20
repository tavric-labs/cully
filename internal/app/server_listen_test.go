package app

import (
	"context"
	"net"
	"net/http"
	"strings"
	"testing"
)

func TestServeReportsListenerFailureCause(t *testing.T) {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	addr := l.Addr().String()
	err = serve(context.Background(), addr, http.NotFoundHandler())
	if err == nil || !strings.Contains(err.Error(), addr) || !strings.Contains(err.Error(), "in use") {
		t.Fatalf("error lacks address or cause: %v", err)
	}
}
