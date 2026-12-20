package panel

import (
	"bytes"
	"compress/gzip"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"time"
)

const ChunkSize = 192 << 10

type Request struct {
	AcceptGzip   bool   `json:"acceptGzip,omitempty"`
	Method       string `json:"method"`
	Path         string `json:"path"`
	Query        string `json:"query,omitempty"`
	Origin       string `json:"origin"`
	Prefix       string `json:"prefix"`
	ContentType  string `json:"contentType,omitempty"`
	PVETicket    string `json:"pveTicket,omitempty"`
	PVECSRF      string `json:"pveCSRF,omitempty"`
	Body         []byte `json:"body,omitempty"`
	Offset       int    `json:"offset,omitempty"`
	UploadID     string `json:"uploadId,omitempty"`
	UploadOffset int    `json:"uploadOffset,omitempty"`
	UploadMore   bool   `json:"uploadMore,omitempty"`
}
type Response struct {
	Gzip   bool        `json:"gzip,omitempty"`
	Status int         `json:"status"`
	Header http.Header `json:"header"`
	Body   []byte      `json:"body"`
	More   bool        `json:"more"`
}

type upload struct {
	request Request
	data    []byte
	expires time.Time
}

type Bridge struct {
	mu      sync.Mutex
	uploads map[string]upload
}

func (b *Bridge) Serve(ctx context.Context, handler http.Handler, raw json.RawMessage) (json.RawMessage, error) {
	var req Request
	if err := json.Unmarshal(raw, &req); err != nil {
		return nil, err
	}
	if req.UploadID == "" {
		return Serve(ctx, handler, raw)
	}
	if len(req.UploadID) != 32 || req.Method == "GET" || req.UploadOffset < 0 {
		return nil, errors.New("invalid panel upload")
	}
	b.mu.Lock()
	if b.uploads == nil {
		b.uploads = make(map[string]upload)
	}
	now := time.Now()
	for id, item := range b.uploads {
		if now.After(item.expires) {
			delete(b.uploads, id)
		}
	}
	item, exists := b.uploads[req.UploadID]
	if !exists {
		if req.UploadOffset != 0 || len(b.uploads) >= 16 {
			b.mu.Unlock()
			return nil, errors.New("panel upload unavailable")
		}
		item.request = req
		item.request.Body = nil
	} else if item.request.Method != req.Method || item.request.Path != req.Path || item.request.Query != req.Query || item.request.Origin != req.Origin || item.request.Prefix != req.Prefix || item.request.ContentType != req.ContentType || item.request.PVETicket != req.PVETicket || item.request.PVECSRF != req.PVECSRF || len(item.data) != req.UploadOffset {
		delete(b.uploads, req.UploadID)
		b.mu.Unlock()
		return nil, errors.New("panel upload sequence mismatch")
	}
	if len(item.data)+len(req.Body) > 2<<20 {
		delete(b.uploads, req.UploadID)
		b.mu.Unlock()
		return nil, errors.New("panel upload exceeds 2 MiB")
	}
	item.data = append(item.data, req.Body...)
	item.expires = now.Add(time.Minute)
	if req.UploadMore {
		b.uploads[req.UploadID] = item
		b.mu.Unlock()
		return json.Marshal(Response{Status: http.StatusContinue})
	}
	delete(b.uploads, req.UploadID)
	b.mu.Unlock()
	item.request.Body = item.data
	item.request.UploadID = ""
	item.request.UploadOffset = 0
	item.request.UploadMore = false
	body, err := json.Marshal(item.request)
	if err != nil {
		return nil, err
	}
	return Serve(ctx, handler, body)
}

func Serve(ctx context.Context, handler http.Handler, raw json.RawMessage) (json.RawMessage, error) {
	var req Request
	if err := json.Unmarshal(raw, &req); err != nil {
		return nil, err
	}
	switch req.Method {
	case "GET", "POST", "PUT", "DELETE":
	default:
		return nil, errors.New("unsupported panel method")
	}
	if !strings.HasPrefix(req.Path, "/") || strings.HasPrefix(req.Path, "//") || strings.Contains(req.Path, "\\") || req.Offset < 0 {
		return nil, errors.New("invalid panel path")
	}
	if req.Offset > 0 && req.Method != "GET" {
		return nil, errors.New("panel mutations cannot be replayed")
	}
	parsed, err := url.ParseRequestURI(req.Path)
	if err != nil || parsed.Path != req.Path || parsed.RawQuery != "" {
		return nil, errors.New("invalid panel path")
	}
	u := &url.URL{Path: req.Path, RawQuery: req.Query}
	r, err := http.NewRequestWithContext(ctx, req.Method, "http://panel.local"+u.String(), bytes.NewReader(req.Body))
	if err != nil {
		return nil, err
	}
	r.Header.Set("Content-Type", req.ContentType)
	r.Header.Set("X-OpenQZ-Panel-Origin", req.Origin)
	r.Header.Set("X-OpenQZ-Panel-Prefix", req.Prefix)
	if strings.HasPrefix(req.Path, "/integrations/pve/") {
		r.Header.Set("X-OpenQZ-PVE-Ticket", req.PVETicket)
		r.Header.Set("CSRFPreventionToken", req.PVECSRF)
	}
	w := httptest.NewRecorder()
	handler.ServeHTTP(w, r)
	res := w.Result()
	defer res.Body.Close()
	b, err := io.ReadAll(io.LimitReader(res.Body, 16<<20+1))
	if err != nil {
		return nil, err
	}
	if len(b) > 16<<20 {
		return nil, errors.New("panel response exceeds 16 MiB")
	}
	// Only compress public static assets. A request from an older master
	// still gets the original bytes, with the original chunk offsets.
	compressed := false
	if req.AcceptGzip && req.Method == "GET" && res.StatusCode == 200 && len(b) >= 16<<10 &&
		(strings.HasSuffix(req.Path, ".js") || strings.HasSuffix(req.Path, ".mjs") || strings.HasSuffix(req.Path, ".css")) &&
		(strings.HasPrefix(req.Path, "/assets/") || strings.HasPrefix(req.Path, "/plugin-ui/") ||
			strings.HasPrefix(req.Path, "/integrations/pve/") && !strings.HasPrefix(req.Path, "/integrations/pve/api2/")) {
		var buf bytes.Buffer
		zw, _ := gzip.NewWriterLevel(&buf, gzip.BestSpeed)
		if _, err := zw.Write(b); err != nil {
			return nil, err
		}
		if err := zw.Close(); err != nil {
			return nil, err
		}
		if buf.Len() < len(b) {
			b, compressed = buf.Bytes(), true
		}
	}
	if req.Offset > len(b) {
		return nil, fmt.Errorf("panel response changed while reading")
	}
	end := req.Offset + ChunkSize
	more := end < len(b)
	if !more {
		end = len(b)
	}
	if more && req.Method != "GET" {
		return nil, errors.New("panel mutation response exceeds transfer limit")
	}
	return json.Marshal(Response{Status: res.StatusCode, Header: res.Header, Body: b[req.Offset:end], More: more, Gzip: compressed})
}
