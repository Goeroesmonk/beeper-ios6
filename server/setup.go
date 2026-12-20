package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// Session is the Matrix login created by the console "login" wizard.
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

// --- Beeper email-code login ---
//
// This is the same flow Beeper's own Matrix adapter uses in its
// get-access-token script (github.com/beeper/chat-adapter-matrix). It is not
// a documented public API, so it may change.

const beeperLoginAuth = "Bearer BEEPER-PRIVATE-API-PLEASE-DONT-USE"

var httpClient = &http.Client{Timeout: 30 * time.Second}

// beeperDomain turns https://matrix.beeper.com into beeper.com.
func beeperDomain(homeserver string) string {
	u, err := url.Parse(homeserver)
	if err != nil || u.Host == "" {
		return "beeper.com"
	}
	return strings.TrimPrefix(u.Hostname(), "matrix.")
}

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

// beeperStartLogin emails a login code and returns the request ID.
func beeperStartLogin(ctx context.Context, homeserver, email string) (string, error) {
	api := "https://api." + beeperDomain(homeserver)
	var start struct {
		Request string `json:"request"`
	}
	if err := postJSON(ctx, api+"/user/login", beeperLoginAuth, struct{}{}, &start); err != nil {
		return "", err
	}
	if start.Request == "" {
		return "", errors.New("Beeper didn't return a login request")
	}
	err := postJSON(ctx, api+"/user/login/email", beeperLoginAuth, map[string]string{"request": start.Request, "email": email}, nil)
	return start.Request, err
}

// beeperFinishLogin exchanges the emailed code for a Matrix session.
func beeperFinishLogin(ctx context.Context, homeserver, request, code, deviceName string) (*Session, error) {
	api := "https://api." + beeperDomain(homeserver)
	var res struct {
		Token string `json:"token"`
	}
	if err := postJSON(ctx, api+"/user/login/response", beeperLoginAuth,
		map[string]string{"request": request, "response": code}, &res); err != nil {
		return nil, err
	}
	var login struct {
		AccessToken string `json:"access_token"`
		UserID      string `json:"user_id"`
		DeviceID    string `json:"device_id"`
	}
	err := postJSON(ctx, strings.TrimRight(homeserver, "/")+"/_matrix/client/v3/login", "", map[string]string{
		"type":                        "org.matrix.login.jwt",
		"token":                       res.Token,
		"device_id":                   "OLDBEEP_" + strings.ToUpper(randomHex(4)),
		"initial_device_display_name": deviceName,
	}, &login)
	if err != nil {
		return nil, err
	}
	return &Session{Homeserver: homeserver, UserID: login.UserID, DeviceID: login.DeviceID, AccessToken: login.AccessToken}, nil
}
