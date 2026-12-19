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

func TestImportFileUsesFilePayloadAndMesheryCookies(t *testing.T) {
	dir := t.TempDir()
	manifest := filepath.Join(dir, "demo.yaml")
	content := []byte("apiVersion: v1\nkind: Namespace\nmetadata:\n  name: demo\n")
	if err := os.WriteFile(manifest, content, 0600); err != nil { t.Fatal(err) }
	credentials := &mesheryToken{Token: "user-token", Provider: "Test Provider"}

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/api/pattern/import" { t.Errorf("unexpected request: %s %s", r.Method, r.URL.Path) }
		if c, err := r.Cookie("token"); err != nil || c.Value != "user-token" { t.Errorf("token cookie missing or incorrect: %v", err) }
		if c, err := r.Cookie("meshery-provider"); err != nil || c.Value != "Test Provider" { t.Errorf("provider cookie missing or incorrect: %v", err) }
		var payload struct {
			Name string `json:"name"`
			File []byte `json:"file"`
			FileName string `json:"fileName"`
		}
		if err := json.NewDecoder(r.Body).Decode(&payload); err != nil { t.Errorf("decode payload: %v", err) }
		if payload.Name != "demo" || payload.FileName != "demo.yaml" || string(payload.File) != string(content) { t.Errorf("unexpected payload: %#v", payload) }
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`[{"id":"design-123","name":"demo"}]`))
	}))
	defer server.Close()

	got, err := importFile(server.Client(), server.URL, credentials, manifest)
	if err != nil { t.Fatal(err) }
	if got.ID != "design-123" || got.Name != "demo" { t.Fatalf("unexpected design: %#v", got) }
}

func TestReadMesheryTokenRequiresBothFields(t *testing.T) {
	path := filepath.Join(t.TempDir(), "auth.json")
	if err := os.WriteFile(path, []byte(`{"token":"abc"}`), 0600); err != nil { t.Fatal(err) }
	if _, err := readMesheryToken(path); err == nil || !strings.Contains(err.Error(), "meshery-provider") {
		t.Fatalf("expected missing provider error, got %v", err)
	}
}

func TestImportFileReportsAPIError(t *testing.T) {
	manifest := filepath.Join(t.TempDir(), "demo.yaml")
	if err := os.WriteFile(manifest, []byte("kind: Namespace\n"), 0600); err != nil { t.Fatal(err) }
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.Error(w, "unauthorized", http.StatusUnauthorized)
	}))
	defer server.Close()
	_, err := importFile(server.Client(), server.URL, &mesheryToken{Token: "bad", Provider: "provider"}, manifest)
	if err == nil || !strings.Contains(err.Error(), "401 Unauthorized") { t.Fatalf("expected API error, got %v", err) }
}
