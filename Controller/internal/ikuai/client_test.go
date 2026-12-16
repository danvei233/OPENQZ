package ikuai

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"openqz/controller/internal/hyperv"
	"openqz/domain"
	"testing"
)

func TestUnlabelledRulesRequireExactID(t *testing.T) {
	rows := []hyperv.Rule{{ID: "11"}, {ID: "12"}, {ID: "13", Label: "other"}}
	for _, id := range []string{"", "11", "12", "99"} {
		got, err := lookup(rows, id, "")
		if err != nil || (id == "11" || id == "12") && got.ID != id || (id == "" || id == "99") && got.ID != "" {
			t.Fatalf("lookup(%q) = %+v, %v", id, got, err)
		}
	}
	if _, err := lookup(rows, "13", ""); !errors.Is(err, domain.ErrRouterRuleChanged) {
		t.Fatal(err)
	}
}

func TestCreateProtectsPairedPortAndUnconfirmedWrite(t *testing.T) {
	for _, occupied := range []bool{true, false} {
		added := false
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			var req struct{ Action string }
			_ = json.NewDecoder(r.Body).Decode(&req)
			if req.Action == "add" {
				if occupied {
					t.Error("wrote over external UDP range")
				}
				added = true
				_, _ = w.Write([]byte(`{"Result":30000}`))
			} else if added {
				w.WriteHeader(503)
			} else if occupied {
				_, _ = w.Write([]byte(`{"Result":30000,"Data":{"total":1,"data":[{"id":"1","comment":"other","protocol":"udp","wan_port":"80,3000-3010"}]}}`))
			} else {
				_, _ = w.Write([]byte(`{"Result":30000,"Data":{"total":0,"data":[]}}`))
			}
		}))
		client, err := New(Config{URL: server.URL, Username: "test", Password: "test"})
		if err != nil {
			t.Fatal(err)
		}
		client.loggedIn = true
		_, err = client.Create(context.Background(), hyperv.Rule{External: "3001", Label: "ours", Protocol: "tcp"})
		server.Close()
		want := domain.ErrMappingUnconfirmed
		if occupied {
			want = domain.ErrMappingConflict
		}
		if !errors.Is(err, want) {
			t.Fatalf("occupied=%v: %v", occupied, err)
		}
	}
}

func TestHTTPRouterLoginAndCompleteDNATInventory(t *testing.T) {
	pages := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Path == "/Action/login" {
			http.SetCookie(w, &http.Cookie{Name: "sess", Value: "test"})
			_, _ = w.Write([]byte(`{"Result":10000}`))
			return
		}
		if _, err := r.Cookie("sess"); err != nil {
			t.Error("authenticated router session missing")
		}
		var body struct{ Param map[string]string }
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Error(err)
		}
		pages++
		start, count := 0, 100
		if body.Param["limit"] == "100,100" {
			start, count = 100, 37
		}
		rows := make([]map[string]any, 0, count)
		for id := start + 1; id <= start+count; id++ {
			rows = append(rows, map[string]any{"id": id, "comment": "existing-business"})
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"Result": 30000, "Data": map[string]any{"total": 137, "data": rows}})
	}))
	defer server.Close()
	client, err := New(Config{URL: server.URL, Username: "operator", Password: "test"})
	if err != nil {
		t.Fatal(err)
	}
	rows, err := client.List(context.Background())
	if err != nil || len(rows) != 137 || pages != 2 || rows[136].ID != "137" {
		t.Fatalf("paged inventory count=%d pages=%d err=%v", len(rows), pages, err)
	}
}

func TestConnectionAuthenticatesWithoutDNATCalls(t *testing.T) {
	loginCalls, actionCalls := 0, 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Path == "/Action/login" {
			loginCalls++
			_, _ = w.Write([]byte(`{"Result":10000}`))
			return
		}
		actionCalls++
		_, _ = w.Write([]byte(`{"Result":30000}`))
	}))
	defer server.Close()
	client, err := New(Config{URL: server.URL, Username: "operator", Password: "test"})
	if err != nil {
		t.Fatal(err)
	}
	if err := client.TestConnection(context.Background()); err != nil {
		t.Fatal(err)
	}
	if loginCalls != 1 || actionCalls != 0 {
		t.Fatalf("login calls=%d DNAT calls=%d", loginCalls, actionCalls)
	}
}
