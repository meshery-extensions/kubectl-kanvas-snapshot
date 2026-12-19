package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestImportFileUsesFilePayloadAndUserToken(t *testing.T) {
	dir := t.TempDir()
	manifest := filepath.Join(dir, "demo.yaml")
	content := []byte("apiVersion: v1\nkind: Namespace\nmetadata:\n  name: demo\n")
	if err := os.WriteFile(manifest, content, 0600); err != nil {
		t.Fatal(err)
	}

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/api/pattern/import" {
			t.Errorf("unexpected request: %s %s", r.Method, r.URL.Path)
		}
		if got := r.Header.Get("Authorization"); got != "Bearer user-token" {
			t.Errorf("authorization = %q", got)
		}
		var payload struct {
			Name     string `json:"name"`
			File     []byte `json:"file"`
			FileName string `json:"fileName"`
		}
		if err := json.NewDecoder(r.Body).Decode(&payload); err != nil {
			t.Errorf("decode payload: %v", err)
		}
		if payload.Name != "demo" || payload.FileName != "demo.yaml" || string(payload.File) != string(content) {
			t.Errorf("unexpected payload: %#v", payload)
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`[{"id":"design-123","name":"demo"}]`))
	}))
	defer server.Close()

	got, err := importFile(server.Client(), server.URL, "user-token", manifest)
	if err != nil {
		t.Fatal(err)
	}
	if got.ID != "design-123" || got.Name != "demo" {
		t.Fatalf("unexpected design: %#v", got)
	}
}

func TestImportFileReportsAPIError(t *testing.T) {
	dir := t.TempDir()
	manifest := filepath.Join(dir, "demo.yaml")
	if err := os.WriteFile(manifest, []byte("kind: Namespace\n"), 0600); err != nil {
		t.Fatal(err)
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.Error(w, "unauthorized", http.StatusUnauthorized)
	}))
	defer server.Close()

	_, err := importFile(server.Client(), server.URL, "bad-token", manifest)
	if err == nil || !strings.Contains(err.Error(), "401 Unauthorized") {
		t.Fatalf("expected API error, got %v", err)
	}
}
