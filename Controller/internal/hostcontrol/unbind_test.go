package hostcontrol

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gorilla/websocket"
	hostwire "openqz/host-protocol"
)

func TestHostReleaseAndRevocation(t *testing.T) {
	pub, key, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	master := strings.Repeat("a", 64)
	id := Identity{hostwire.Binding{Master: master, HostID: 33, Epoch: 1}, key}
	for _, tc := range []struct {
		name, origin, reply       string
		release, revoked, success bool
	}{
		{"signed release", master, "unbound", true, false, true},
		{"old master", master, "binding_invalid", true, false, false},
		{"admin revoked", master, "binding_invalid", false, true, false},
		{"origin changed", strings.Repeat("b", 64), "binding_invalid", false, false, false},
		{"offline", master, "", false, false, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				ws, err := (&websocket.Upgrader{}).Upgrade(w, r, nil)
				if err != nil {
					t.Error(err)
					return
				}
				defer ws.Close()
				if tc.reply == "" {
					return
				}
				ch, _ := hostwire.Random()
				_ = ws.WriteJSON(hostwire.Message{Version: hostwire.Version, Kind: "challenge", Challenge: ch, Binding: hostwire.Binding{Master: tc.origin}})
				var m hostwire.Message
				err = ws.ReadJSON(&m)
				if tc.origin != master {
					if err == nil {
						t.Error("sent proof to a different master")
					}
					return
				}
				purpose := "authenticate"
				if tc.release {
					purpose = "unbind"
				}
				if err != nil || m.Kind != purpose || m.Binding != id.Binding || !hostwire.Check(hostwire.Encode(pub), id.Proof(ch, purpose), m.Signature) {
					t.Error("wrong proof")
					return
				}
				_ = ws.WriteJSON(hostwire.Message{Version: hostwire.Version, Kind: tc.reply})
			}))
			defer s.Close()
			c := &Client{s.URL, s.Client()}
			var got error
			if tc.release {
				got = c.Unbind(t.Context(), id)
			} else {
				_, got = c.connect(t.Context(), id, func(context.Context) hostwire.Sample { return hostwire.Sample{} })
			}
			if (got == nil) != tc.success || errors.Is(got, ErrRevoked) != tc.revoked {
				t.Fatalf("unexpected release outcome: %v", got)
			}
		})
	}
}
