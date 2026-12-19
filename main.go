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
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"
)

const defaultMesheryURL = "https://cloud.meshery.io"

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
		return errors.New("usage: kubectl-kanvas snapshot [--meshery-url URL] [--token-file PATH] <manifest.yaml> [<manifest.yaml> ...]")
	}

	fs := flag.NewFlagSet("snapshot", flag.ContinueOnError)
	fs.SetOutput(stderr)
	mesheryURL := fs.String("meshery-url", envOr("MESHERY_URL", defaultMesheryURL), "Meshery server URL (or MESHERY_URL)")
	tokenFile := fs.String("token-file", "", "path to a file containing your Meshery token")
	tokenFlag := fs.String("token", "", "Meshery token (or MESHERY_TOKEN); prefer --token-file")
	if err := fs.Parse(args[1:]); err != nil {
		return err
	}
	files := fs.Args()
	if len(files) == 0 {
		return errors.New("provide at least one local YAML manifest file")
	}

	token := strings.TrimSpace(*tokenFlag)
	if token == "" {
		token = strings.TrimSpace(os.Getenv("MESHERY_TOKEN"))
	}
	if *tokenFile != "" {
		value, err := os.ReadFile(*tokenFile)
		if err != nil {
			return fmt.Errorf("read token file: %w", err)
		}
		token = strings.TrimSpace(string(value))
	}
	if token == "" {
		return errors.New("Meshery token required: use --token-file or MESHERY_TOKEN")
	}

	client := &http.Client{Timeout: 60 * time.Second}
	for _, file := range files {
		design, err := importFile(client, strings.TrimRight(*mesheryURL, "/"), token, file)
		if err != nil {
			return fmt.Errorf("import %q: %w", file, err)
		}
		fmt.Fprintf(stdout, "Imported %s (ID: %s)\n", design.Name, design.ID)
		fmt.Fprintf(stdout, "Design: %s\n", strings.TrimRight(*mesheryURL, "/")+"/design/"+design.ID)
	}
	return nil
}

func importFile(client *http.Client, baseURL, token, path string) (*importedDesign, error) {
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
	req.Header.Set("Authorization", "Bearer "+token)

	resp, err := client.Do(req)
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
