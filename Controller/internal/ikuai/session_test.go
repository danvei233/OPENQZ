package ikuai

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	"openqz/controller/internal/hyperv"
	"openqz/domain"
)

func TestRouterSessionExpiry(t *testing.T) {
	for _, mode := range []string{"once", "twice", "write"} {
		t.Run(mode, func(t *testing.T) {
			logins, reads, writes := 0, 0, 0
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path == "/Action/login" {
					if _, err := r.Cookie("sess_key"); err == nil {
						t.Error("old session cookie sent on login")
					}
					logins++
					http.SetCookie(w, &http.Cookie{Name: "sess_key", Value: "test", Path: "/"})
					w.Write([]byte(`{"Result":10000}`))
					return
				}
				var req struct{ Action string }
				json.NewDecoder(r.Body).Decode(&req)
				if req.Action == "add" {
					writes++
				} else {
					reads++
				}
				if req.Action == "add" || mode == "twice" && reads <= 2 || mode == "once" && reads == 1 {
					w.Write([]byte(`{"Result":10014}`))
					return
				}
				w.Write([]byte(`{"Result":30000,"Data":{"data":[],"total":0}}`))
			}))
			defer srv.Close()
			c, err := New(Config{URL: srv.URL, Username: "test", Password: "test"})
			if err != nil {
				t.Fatal(err)
			}
			if mode == "write" {
				_, err = c.Create(t.Context(), hyperv.Rule{External: "3001", Label: "ours", Protocol: "tcp"})
				if writes != 1 || !errors.Is(err, domain.ErrMappingUnconfirmed) || !errors.Is(err, domain.ErrRouterSession) {
					t.Fatalf("writes=%d err=%v", writes, err)
				}
			} else {
				_, err = c.List(t.Context())
				if mode == "twice" && !errors.Is(err, domain.ErrRouterSession) || mode == "once" && err != nil {
					t.Fatal(err)
				}
			}
			if logins != 2 || reads != 2 {
				t.Fatalf("logins=%d reads=%d", logins, reads)
			}
			if mode == "twice" {
				if _, err := c.List(t.Context()); err != nil || logins != 3 {
					t.Fatalf("next request: %v logins=%d", err, logins)
				}
			}
		})
	}
}
