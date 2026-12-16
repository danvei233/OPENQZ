package httpapi_test

import (
	"bytes"
	"context"
	"encoding/json"
	"image"
	"image/color"
	"image/png"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"openqz/internal/httpapi"
	"openqz/internal/master"
	"openqz/internal/store"
)

func TestSiteImageUpload(t *testing.T) {
	dir := t.TempDir()
	db, err := store.Open("sqlite", dir+"/site.db", make([]byte, 32))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	service := master.New(db, fixture{})
	if err := service.Bootstrap(context.Background(), "root", "root-password"); err != nil {
		t.Fatal(err)
	}
	handler := httpapi.New(service, httpapi.Config{SiteImageDir: dir + "/images"})
	login := httptest.NewRequest(http.MethodPost, "/api/v1/admin/login", strings.NewReader(`{"username":"root","password":"root-password"}`))
	login.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, login)
	var session struct {
		Token string `json:"token"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &session); err != nil || session.Token == "" {
		t.Fatalf("login failed: %s", rec.Body)
	}
	imageData := image.NewRGBA(image.Rect(0, 0, 1, 1))
	imageData.Set(0, 0, color.White)
	var pngData bytes.Buffer
	if err := png.Encode(&pngData, imageData); err != nil {
		t.Fatal(err)
	}
	upload := func(data []byte, token string) *httptest.ResponseRecorder {
		t.Helper()
		var body bytes.Buffer
		form := multipart.NewWriter(&body)
		part, err := form.CreateFormFile("image", "test.png")
		if err != nil {
			t.Fatal(err)
		}
		if _, err := part.Write(data); err != nil {
			t.Fatal(err)
		}
		if err := form.Close(); err != nil {
			t.Fatal(err)
		}
		req := httptest.NewRequest(http.MethodPost, "/api/v1/admin/settings/site-images", &body)
		req.Header.Set("Content-Type", form.FormDataContentType())
		if token != "" {
			req.Header.Set("Authorization", "Bearer "+token)
		}
		result := httptest.NewRecorder()
		handler.ServeHTTP(result, req)
		return result
	}
	if result := upload(pngData.Bytes(), ""); result.Code != http.StatusUnauthorized {
		t.Fatalf("anonymous upload: %d", result.Code)
	}
	if result := upload([]byte("<html>invalid</html>"), session.Token); result.Code != http.StatusBadRequest {
		t.Fatalf("invalid image: %d %s", result.Code, result.Body)
	}
	result := upload(pngData.Bytes(), session.Token)
	if result.Code != http.StatusCreated {
		t.Fatalf("upload: %d %s", result.Code, result.Body)
	}
	var payload struct {
		URL string `json:"url"`
	}
	if err := json.Unmarshal(result.Body.Bytes(), &payload); err != nil || !strings.HasPrefix(payload.URL, "/api/v1/site-images/") {
		t.Fatalf("upload response: %s", result.Body)
	}
	result = httptest.NewRecorder()
	handler.ServeHTTP(result, httptest.NewRequest(http.MethodGet, payload.URL, nil))
	if result.Code != http.StatusOK || !bytes.Equal(result.Body.Bytes(), pngData.Bytes()) || result.Header().Get("Content-Type") != "image/png" {
		t.Fatalf("download: %d %v", result.Code, result.Header())
	}
}
