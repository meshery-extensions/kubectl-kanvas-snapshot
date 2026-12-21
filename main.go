// Copyright Meshery Authors
// Licensed under the Apache License, Version 2.0.

package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"
)

const defaultMesheryURL = "https://cloud.meshery.io"

type mesheryToken struct {
	Token    string `json:"token"`
	Provider string `json:"meshery-provider"`
}

type importPayload struct {
	Name     string `json:"name"`
	File     []byte `json:"file"`
	FileName string `json:"fileName"`
}

type importedDesign struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

func main() {
	if err := run(os.Args[1:], os.Stdout, os.Stderr); err != nil {
		fmt.Fprintln(os.Stderr, "Error:", err)
		os.Exit(1)
	}
}

func run(args []string, stdout, stderr io.Writer) error {
	if len(args) == 0 || args[0] != "snapshot" {
		return errors.New("usage: kubectl-kanvas snapshot --token-file PATH <manifest.yaml> [<manifest.yaml> ...]")
	}

	fs := flag.NewFlagSet("snapshot", flag.ContinueOnError)
	fs.SetOutput(stderr)
	mesheryURL := fs.String("meshery-url", envOr("MESHERY_URL", defaultMesheryURL), "Meshery server URL (or MESHERY_URL)")
	tokenFile := fs.String("token-file", envOr("MESHERY_TOKEN_FILE", ""), "Meshery auth JSON file from mesheryctl (or MESHERY_TOKEN_FILE)")
	if err := fs.Parse(args[1:]); err != nil {
		return err
	}
	files := fs.Args()
	if len(files) == 0 {
		return errors.New("provide at least one local YAML manifest file")
	}

	// Validate the destination before reading credentials or attaching cookies.
	parsedURL, err := validateMesheryURL(*mesheryURL)
	if err != nil {
		return err
	}
	baseURL := strings.TrimRight(parsedURL.String(), "/")

	if strings.TrimSpace(*tokenFile) == "" {
		return errors.New("Meshery auth file required: use --token-file or MESHERY_TOKEN_FILE")
	}
	credentials, err := readMesheryToken(*tokenFile)
	if err != nil {
		return err
	}

	client := &http.Client{Timeout: 60 * time.Second}
	for _, file := range files {
		design, err := importFile(client, baseURL, credentials, file)
		if err != nil {
			return fmt.Errorf("import %q: %w", file, err)
		}
		fmt.Fprintf(stdout, "Imported %s (ID: %s)\n", design.Name, design.ID)
		fmt.Fprintf(stdout, "Design: %s/design/%s\n", baseURL, design.ID)
	}
	return nil
}

// validateMesheryURL permits HTTPS destinations and HTTP only for loopback
// development servers. Credentials must never be sent to a remote cleartext URL.
func validateMesheryURL(raw string) (*url.URL, error) {
	parsed, err := url.Parse(strings.TrimSpace(raw))
	if err != nil {
		return nil, fmt.Errorf("invalid Meshery URL: %w", err)
	}
	if parsed.Scheme != "https" && parsed.Scheme != "http" {
		return nil, errors.New("Meshery URL must use https (http is allowed only for localhost or a loopback IP)")
	}
	if parsed.Hostname() == "" || parsed.User != nil || parsed.RawQuery != "" || parsed.ForceQuery || parsed.Fragment != "" {
		return nil, errors.New("Meshery URL must be an absolute server URL without user information, query, or fragment")
	}
	if parsed.Path != "" && parsed.Path != "/" {
		return nil, errors.New("Meshery URL must point to the server root")
	}
	if parsed.Scheme == "http" && !isLoopbackHost(parsed.Hostname()) {
		return nil, errors.New("insecure HTTP is allowed only for localhost or a loopback IP; use HTTPS for remote Meshery servers")
	}
	return parsed, nil
}

func isLoopbackHost(host string) bool {
	if strings.EqualFold(host, "localhost") {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

func sameOrigin(a, b *url.URL) bool {
	return strings.EqualFold(a.Scheme, b.Scheme) &&
		strings.EqualFold(a.Hostname(), b.Hostname()) &&
		effectivePort(a) == effectivePort(b)
}

func effectivePort(u *url.URL) string {
	if port := u.Port(); port != "" {
		return port
	}
	if strings.EqualFold(u.Scheme, "https") {
		return "443"
	}
	if strings.EqualFold(u.Scheme, "http") {
		return "80"
	}
	return ""
}

func readMesheryToken(path string) (*mesheryToken, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("read Meshery auth file: %w", err)
	}
	var credentials mesheryToken
	if err := json.Unmarshal(data, &credentials); err != nil {
		return nil, fmt.Errorf("parse Meshery auth file: %w", err)
	}
	if strings.TrimSpace(credentials.Token) == "" || strings.TrimSpace(credentials.Provider) == "" {
		return nil, errors.New("Meshery auth file must contain non-empty \"token\" and \"meshery-provider\" values")
	}
	return &credentials, nil
}

func importFile(client *http.Client, baseURL string, credentials *mesheryToken, path string) (*importedDesign, error) {
	parsedURL, err := validateMesheryURL(baseURL)
	if err != nil {
		return nil, err
	}
	baseURL = strings.TrimRight(parsedURL.String(), "/")

	content, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	fileName := filepath.Base(path)
	name := strings.TrimSuffix(fileName, filepath.Ext(fileName))
	payload, err := json.Marshal(importPayload{Name: name, File: content, FileName: fileName})
	if err != nil {
		return nil, fmt.Errorf("encode import request: %w", err)
	}

	req, err := http.NewRequest(http.MethodPost, baseURL+"/api/pattern/import", bytes.NewReader(payload))
	if err != nil {
		return nil, fmt.Errorf("create import request: %w", err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.AddCookie(&http.Cookie{Name: "token", Value: credentials.Token, HttpOnly: true})
	req.AddCookie(&http.Cookie{Name: "meshery-provider", Value: credentials.Provider, HttpOnly: true})

	// Apply the origin restriction even when the caller supplies a custom client.
	// This prevents authenticated redirects from sending Meshery cookies elsewhere.
	safeClient := *client
	safeClient.CheckRedirect = func(redirectReq *http.Request, via []*http.Request) error {
		if len(via) >= 10 {
			return errors.New("stopped after 10 Meshery redirects")
		}
		if !sameOrigin(parsedURL, redirectReq.URL) {
			return fmt.Errorf("refusing redirect to a different Meshery origin: %s", redirectReq.URL)
		}
		return nil
	}

	resp, err := safeClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("send import request: %w", err)
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if err != nil {
		return nil, fmt.Errorf("read import response: %w", err)
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, fmt.Errorf("Meshery returned %s: %s", resp.Status, strings.TrimSpace(string(body)))
	}

	var designs []importedDesign
	if err := json.Unmarshal(body, &designs); err != nil {
		return nil, fmt.Errorf("decode import response: %w", err)
	}
	if len(designs) == 0 || designs[0].ID == "" {
		return nil, errors.New("Meshery returned no imported design")
	}
	return &designs[0], nil
}

func envOr(key, fallback string) string {
	if value := strings.TrimSpace(os.Getenv(key)); value != "" {
		return value
	}
	return fallback
}
