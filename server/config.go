package main

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// Config is read entirely from environment variables so it maps 1:1 onto
// Pterodactyl egg variables. A .env-style file (DATA_DIR/oldbeep.env) is
// also honoured for running outside Pterodactyl.
type Config struct {
	Homeserver     string
	AccessToken    string
	Username       string
	Password       string
	RecoveryKey    string
	APIToken       string
	ListenAddr     string
	DataDir        string
	PickleKey      string
	TLSCert        string
	TLSKey         string
	DeviceName     string
	TimelineLimit  int
	HideBridgeBots bool
}

func env(key, def string) string {
	if v, ok := os.LookupEnv(key); ok && strings.TrimSpace(v) != "" {
		return strings.TrimSpace(v)
	}
	return def
}

func loadEnvFile(path string) {
	data, err := os.ReadFile(path)
	if err != nil {
		return
	}
	for _, line := range strings.Split(string(data), "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		k, v, ok := strings.Cut(line, "=")
		if !ok {
			continue
		}
		k = strings.TrimSpace(k)
		v = strings.Trim(strings.TrimSpace(v), `"'`)
		if _, exists := os.LookupEnv(k); !exists {
			os.Setenv(k, v)
		}
	}
}

func LoadConfig() (*Config, error) {
	dataDir := env("DATA_DIR", "./data")
	loadEnvFile("oldbeep.env")
	loadEnvFile(filepath.Join(dataDir, "oldbeep.env"))
	dataDir = env("DATA_DIR", "./data")

	port := env("SERVER_PORT", env("PORT", "8080"))
	ip := env("SERVER_IP", "0.0.0.0")
	cfg := &Config{
		Homeserver:     env("HOMESERVER", "https://matrix.beeper.com"),
		AccessToken:    env("ACCESS_TOKEN", ""),
		Username:       env("MATRIX_USER", ""),
		Password:       env("MATRIX_PASSWORD", ""),
		RecoveryKey:    env("RECOVERY_KEY", ""),
		APIToken:       env("API_TOKEN", ""),
		ListenAddr:     env("LISTEN_ADDR", ip+":"+port),
		DataDir:        dataDir,
		PickleKey:      env("PICKLE_KEY", ""),
		TLSCert:        env("TLS_CERT", ""),
		TLSKey:         env("TLS_KEY", ""),
		DeviceName:     env("DEVICE_NAME", "OldBeep (iOS 6)"),
		TimelineLimit:  30,
		HideBridgeBots: env("HIDE_BRIDGE_BOTS", "true") != "false",
	}
	if cfg.APIToken == "" || len(cfg.APIToken) < 12 {
		return nil, fmt.Errorf("API_TOKEN must be set to a random string of at least 12 characters (the iOS app uses it to log in)")
	}
	if cfg.AccessToken == "" && (cfg.Username == "" || cfg.Password == "") {
		return nil, fmt.Errorf("set ACCESS_TOKEN, or MATRIX_USER and MATRIX_PASSWORD")
	}
	if cfg.PickleKey == "" {
		// Derive a stable pickle key from the API token so restarts can
		// read the crypto store. Users can override with PICKLE_KEY.
		cfg.PickleKey = "oldbeep:" + cfg.APIToken
	}
	if err := os.MkdirAll(filepath.Join(cfg.DataDir, "cache"), 0o700); err != nil {
		return nil, err
	}
	return cfg, nil
}
