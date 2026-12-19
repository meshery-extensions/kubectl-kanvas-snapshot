package main

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestImportFileReportsAPIError(t *testing.T) {
	dir := t.TempDir()
	manifest := filepath.Join(dir, "demo.yaml")
	if err := os.WriteFile(manifest, []byte("kind: Namespace\n"), 0600); err != nil { t.Fatal(err) }
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.Error(w, "unauthorized", http.StatusUnauthorized)
	}))
	defer server.Close()
	_, err := importFile(server.Client(), server.URL, "bad-token", manifest)
	if err == nil || !strings.Contains(err.Error(), "401 Unauthorized") { t.Fatalf("expected API error, got %v", err) }
}
