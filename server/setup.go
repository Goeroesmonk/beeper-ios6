package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// Session is OldBeep's Matrix login (the local account on the self-hosted homeserver).
type Session struct {
	Homeserver  string `json:"homeserver"`
	UserID      string `json:"user_id"`
	DeviceID    string `json:"device_id"`
	AccessToken string `json:"access_token"`
}

func sessionPath(cfg *Config) string { return filepath.Join(cfg.DataDir, "session.json") }

func loadSession(cfg *Config) *Session {
	data, err := os.ReadFile(sessionPath(cfg))
	if err != nil {
		return nil
	}
	var s Session
	if json.Unmarshal(data, &s) != nil || s.AccessToken == "" {
		return nil
	}
	return &s
}

func saveSession(cfg *Config, s *Session) error {
	data, _ := json.MarshalIndent(s, "", "  ")
	return os.WriteFile(sessionPath(cfg), data, 0o600)
}

var httpClient = &http.Client{Timeout: 30 * time.Second}

type apiError struct {
	Status  int
	Retries int
	Body    string
}

func (e *apiError) Error() string {
	if e.Status == 403 && e.Retries > 0 {
		return fmt.Sprintf("wrong code (%d tries left)", e.Retries)
	}
	return fmt.Sprintf("HTTP %d: %s", e.Status, strings.TrimSpace(e.Body))
}

func postJSON(ctx context.Context, url, auth string, body, out any) error {
	data, _ := json.Marshal(body)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, url, bytes.NewReader(data))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	if auth != "" {
		req.Header.Set("Authorization", auth)
	}
	resp, err := httpClient.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		e := &apiError{Status: resp.StatusCode, Body: string(raw)}
		var r struct {
			Retries int `json:"retries"`
		}
		if json.Unmarshal(raw, &r) == nil {
			e.Retries = r.Retries
		}
		return e
	}
	if out != nil {
		return json.Unmarshal(raw, out)
	}
	return nil
}
