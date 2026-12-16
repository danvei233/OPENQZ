package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestHelpIsOfflineAndExamplesParse(t *testing.T) {
	t.Setenv("OQC_CONFIG", filepath.Join(t.TempDir(), "missing"))
	for _, c := range commands {
		var b bytes.Buffer
		if e := run(append(strings.Fields(c.path), "--help"), &b); e != nil || !strings.Contains(b.String(), c.desc) {
			t.Fatalf("%s: %v", c.path, e)
		}
		if c.path == "port" && strings.Contains(b.String(), "--source") {
			t.Fatal("leaf arguments leaked")
		}
		if c.example != "" && c.path != "" && c.path != "login" {
			leaf, args, _, err := resolve(strings.Fields(c.example))
			if err != nil {
				t.Fatal(err)
			}
			if _, err = parse(leaf, args); err != nil {
				t.Fatal(c.example, err)
			}
		}
	}
}
func TestSessionScopeAndTerminal(t *testing.T) {
	var logins int
	name := "test-vm"
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/login" {
			var b object
			json.NewDecoder(r.Body).Decode(&b)
			if b["mode"] != "instance" || b["username"] != "test-vm" || b["password"] != "test-secret" {
				t.Error("login")
			}
			logins++
			fmt.Fprint(w, `{"token":"test-session"}`)
			return
		}
		if r.Header.Get("Authorization") != "Bearer test-session" {
			http.Error(w, "expired", 401)
			return
		}
		switch r.URL.Path {
		case "/instances":
			fmt.Fprintf(w, `[{"id":9007199254740993,"name":%q}]`, name)
		case "/instances/9007199254740993/guest/terminal":
			var in object
			json.NewDecoder(r.Body).Decode(&in)
			if in["op"] == "open" {
				fmt.Fprint(w, `{"result":{"handle":"h"}}`)
				return
			}
			if in["handle"] != "h" {
				t.Error("wrong handle")
			}
			if in["op"] == "read" {
				fmt.Fprint(w, `{"result":{"data":"eA=="}}`)
				return
			}
			fmt.Fprint(w, `{"result":true}`)
		default:
			t.Error(r.URL.Path)
		}
	}))
	defer srv.Close()
	a := newClient(config{srv.URL, "test-vm", "test-secret"})
	a.cache = filepath.Join(t.TempDir(), "test")
	os.WriteFile(a.cache, []byte("expired"), 0600)
	for range 2 {
		if _, e := a.connect("info"); e != nil {
			t.Fatal(e)
		}
	}
	if logins != 1 {
		t.Fatal(logins)
	}
	open, e := a.terminalOp("", "open", object{})
	if e != nil {
		t.Fatal(e)
	}
	for _, op := range []string{"resize", "write", "read", "close"} {
		if _, e = a.terminalOp(open["handle"].(string), op, object{}); e != nil {
			t.Fatal(e)
		}
	}
	name = "other"
	if _, err := a.connect("start"); err == nil {
		t.Fatal("wrong instance accepted")
	}
}
func TestPortUpdateReceipts(t *testing.T) {
	for _, state := range []string{"failed", "pending", "succeeded"} {
		t.Run(state, func(t *testing.T) {
			var targets []string
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				switch r.Method {
				case "GET":
					fmt.Fprint(w, `{"rules":[{"id":42,"state":"ready","rule":{"kind":"port","sourcePort":"30122","destinationPort":"22"}}]}`)
				case "DELETE":
					fmt.Fprint(w, `{"state":"succeeded"}`)
				case "POST":
					var d object
					json.NewDecoder(r.Body).Decode(&d)
					targets = append(targets, d["destinationPort"].(string))
					if len(targets) == 1 {
						fmt.Fprintf(w, `{"state":%q}`, state)
					} else {
						fmt.Fprint(w, `{"state":"succeeded"}`)
					}
				}
			}))
			defer srv.Close()
			a := newClient(config{API: srv.URL})
			_, err := a.network("port", "update", options{"id": "42", "target": "23"})
			want := "23"
			if state == "failed" {
				want = "23,22"
			}
			if (err == nil) != (state == "succeeded") || strings.Join(targets, ",") != want {
				t.Fatal(targets, err)
			}
		})
	}
}
func TestCLIErrorIncludesReasonCode(t *testing.T) {
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(409)
		fmt.Fprint(w, `{"code":"INSTANCE_EXPIRED","error":"终端连接受限：实例已到期，请先续期"}`)
	}))
	defer s.Close()
	a := newClient(config{API: s.URL})
	_, err := a.request("POST", "/guest/terminal", nil)
	if err == nil || !strings.Contains(err.Error(), "INSTANCE_EXPIRED") || !strings.Contains(err.Error(), "续期") {
		t.Fatal(err)
	}
}
