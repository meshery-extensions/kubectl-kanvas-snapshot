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

func writeManifest(t *testing.T) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "demo.yaml")
	if err := os.WriteFile(path, []byte("apiVersion: v1\nkind: Namespace\nmetadata:\n  name: demo\n"), 0600); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestImportFileUsesFilePayloadAndMesheryCookies(t *testing.T) {
	manifest := writeManifest(t)
	content, err := os.ReadFile(manifest)
	if err != nil {
		t.Fatal(err)
	}
	credentials := &mesheryToken{Token: "user-token", Provider: "Test Provider"}

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/api/pattern/import" {
			t.Errorf("unexpected request: %s %s", r.Method, r.URL.Path)
		}
		if c, err := r.Cookie("token"); err != nil || c.Value != "user-token" {
			t.Errorf("token cookie missing or incorrect: %v", err)
		}
		if c, err := r.Cookie("meshery-provider"); err != nil || c.Value != "Test Provider" {
			t.Errorf("provider cookie missing or incorrect: %v", err)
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

	got, err := importFile(server.Client(), server.URL, credentials, manifest)
	if err != nil {
		t.Fatal(err)
	}
	if got.ID != "design-123" || got.Name != "demo" {
		t.Fatalf("unexpected design: %#v", got)
	}
}

func TestValidateMesheryURL(t *testing.T) {
	tests := []struct {
		name    string
		rawURL  string
		wantErr bool
	}{
		{name: "remote HTTPS", rawURL: "https://meshery.example.com"},
		{name: "loopback IPv4 HTTP", rawURL: "http://127.0.0.1:9081"},
		{name: "localhost HTTP", rawURL: "http://localhost:9081"},
		{name: "loopback IPv6 HTTP", rawURL: "http://[::1]:9081"},
		{name: "remote HTTP rejected", rawURL: "http://meshery.example.com", wantErr: true},
		{name: "unsupported scheme rejected", rawURL: "ftp://localhost", wantErr: true},
		{name: "relative URL rejected", rawURL: "/meshery", wantErr: true},
		{name: "userinfo rejected", rawURL: "https://user:pass@meshery.example.com", wantErr: true},
		{name: "query rejected", rawURL: "https://meshery.example.com?token=secret", wantErr: true},
		{name: "empty query marker rejected", rawURL: "https://meshery.example.com?", wantErr: true},
		{name: "non-root path rejected", rawURL: "https://meshery.example.com/prefix", wantErr: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := validateMesheryURL(tt.rawURL)
			if (err != nil) != tt.wantErr {
				t.Fatalf("validateMesheryURL(%q) error = %v, wantErr %v", tt.rawURL, err, tt.wantErr)
			}
		})
	}
}

func TestRunRejectsRemoteHTTPBeforeReadingTokenFile(t *testing.T) {
	manifest := writeManifest(t)
	err := run(
		[]string{"snapshot", "--meshery-url", "http://meshery.example.com", "--token-file", filepath.Join(t.TempDir(), "missing-auth.json"), manifest},
		&strings.Builder{},
		&strings.Builder{},
	)
	if err == nil || !strings.Contains(err.Error(), "loopback") {
		t.Fatalf("expected remote HTTP validation error before token-file access, got %v", err)
	}
}

func TestImportFileRejectsCrossOriginRedirect(t *testing.T) {
	manifest := writeManifest(t)
	credentials := &mesheryToken{Token: "user-token", Provider: "Test Provider"}
	var destinationReceivedRequest bool

	destination := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		destinationReceivedRequest = true
		if _, err := r.Cookie("token"); err == nil {
			t.Error("token cookie was sent to a different origin")
		}
		w.WriteHeader(http.StatusOK)
	}))
	defer destination.Close()

	source := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, destination.URL+"/collect", http.StatusTemporaryRedirect)
	}))
	defer source.Close()

	_, err := importFile(source.Client(), source.URL, credentials, manifest)
	if err == nil || !strings.Contains(err.Error(), "different Meshery origin") {
		t.Fatalf("expected cross-origin redirect rejection, got %v", err)
	}
	if destinationReceivedRequest {
		t.Fatal("cross-origin redirect destination received the authenticated request")
	}
}

func TestImportFileAllowsSameOriginRedirect(t *testing.T) {
	manifest := writeManifest(t)
	credentials := &mesheryToken{Token: "user-token", Provider: "Test Provider"}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/pattern/import" {
			http.Redirect(w, r, "/final", http.StatusTemporaryRedirect)
			return
		}
		if r.URL.Path != "/final" {
			t.Errorf("unexpected redirect path: %s", r.URL.Path)
		}
		if c, err := r.Cookie("token"); err != nil || c.Value != "user-token" {
			t.Errorf("same-origin redirect lost token cookie: %v", err)
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`[{"id":"design-redirect","name":"demo"}]`))
	}))
	defer server.Close()

	got, err := importFile(server.Client(), server.URL, credentials, manifest)
	if err != nil {
		t.Fatal(err)
	}
	if got.ID != "design-redirect" {
		t.Fatalf("unexpected design: %#v", got)
	}
}

func TestReadMesheryTokenRequiresBothFields(t *testing.T) {
	path := filepath.Join(t.TempDir(), "auth.json")
	if err := os.WriteFile(path, []byte(`{"token":"abc"}`), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := readMesheryToken(path); err == nil || !strings.Contains(err.Error(), "meshery-provider") {
		t.Fatalf("expected missing provider error, got %v", err)
	}
}

func TestImportFileReportsAPIError(t *testing.T) {
	manifest := writeManifest(t)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.Error(w, "unauthorized", http.StatusUnauthorized)
	}))
	defer server.Close()
	_, err := importFile(server.Client(), server.URL, &mesheryToken{Token: "bad", Provider: "provider"}, manifest)
	if err == nil || !strings.Contains(err.Error(), "401 Unauthorized") {
		t.Fatalf("expected API error, got %v", err)
	}
}
