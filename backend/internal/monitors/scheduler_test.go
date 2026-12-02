package monitors

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestCheckURL(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			t.Errorf("request method = %q, want GET", r.Method)
		}
		if r.URL.Path == "/ok" {
			w.WriteHeader(http.StatusOK)
			return
		}
		w.WriteHeader(http.StatusServiceUnavailable)
	}))
	defer server.Close()

	client := server.Client()
	for _, test := range []struct {
		name string
		url  string
		want int
	}{
		{name: "HTTP 200", url: server.URL + "/ok", want: http.StatusOK},
		{name: "other status", url: server.URL + "/down", want: http.StatusServiceUnavailable},
		{name: "network error", url: "http://127.0.0.1:1", want: 0},
	} {
		t.Run(test.name, func(t *testing.T) {
			if got := checkURL(context.Background(), client, test.url); got != test.want {
				t.Errorf("checkURL() = %d, want %d", got, test.want)
			}
		})
	}
}
