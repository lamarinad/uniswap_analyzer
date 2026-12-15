package blockchain

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestRetryTransportRepeatsAfter500(t *testing.T) {
	var n int
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n++
		body, _ := io.ReadAll(r.Body)
		if string(body) != "ping" {
			t.Errorf("body %q", body)
		}
		if n == 1 {
			http.Error(w, "busy", http.StatusBadGateway)
			return
		}
		w.Write([]byte("ok"))
	}))
	defer srv.Close()

	client := &http.Client{Transport: retryTransport{base: http.DefaultTransport, limit: time.Second}}
	resp, err := client.Post(srv.URL, "text/plain", strings.NewReader("ping"))
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	got, _ := io.ReadAll(resp.Body)
	if n != 2 || resp.StatusCode != 200 || string(got) != "ok" {
		t.Fatalf("n=%d status=%d body=%q", n, resp.StatusCode, got)
	}
}

func TestRetryTransportStopsAtLimit(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		time.Sleep(time.Second)
		w.Write([]byte("late"))
	}))
	defer srv.Close()

	client := &http.Client{Transport: retryTransport{base: http.DefaultTransport, limit: 100 * time.Millisecond}}
	start := time.Now()
	resp, err := client.Get(srv.URL)
	if resp != nil {
		resp.Body.Close()
	}
	if err == nil {
		t.Fatal("ждали обрыв по таймауту")
	}
	// две попытки по 100 мс, а не минута молчания
	if elapsed := time.Since(start); elapsed > 800*time.Millisecond {
		t.Fatalf("ждали %s", elapsed)
	}
}
