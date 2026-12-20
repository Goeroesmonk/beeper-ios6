package main

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"gopkg.in/yaml.v3"
)

// Config comes from config.yml (created with defaults on first start).
// The Beeper login normally isn't in here: type "login" in the console and
// the session is stored in data/session.json. PUBLIC_URL (the only egg
// variable) and a few other environment variables override the file.
type Config struct {
	Homeserver  string `yaml:"homeserver"`
	AccessToken string `yaml:"access_token"`
	Username    string `yaml:"username"`
	Password    string `yaml:"password"`
	RecoveryKey string `yaml:"recovery_key"`

	APIToken  string `yaml:"api_token"`
	PublicURL string `yaml:"public_url"`
	Listen    string `yaml:"listen"`
	ShowQR    bool   `yaml:"show_qr"`

	DataDir        string `yaml:"data_dir"`
	DeviceName     string `yaml:"device_name"`
	HideBridgeBots bool   `yaml:"hide_bridge_bots"`
	Debug          bool   `yaml:"debug"`

	// Not in the file.
	ListenAddr    string `yaml:"-"`
	PickleKey     string `yaml:"-"`
	TimelineLimit int    `yaml:"-"`
	Path          string `yaml:"-"`
}

const configTemplate = `# OldBeep server configuration. Restart the server after editing.
#
# You normally don't need to touch this file: type "login you@email.com"
# in the server console to sign in to Beeper.

# Address the iPhone connects to: your reverse proxy's HTTPS URL,
# e.g. https://chat.example.com  (the "Public URL" on the Startup tab overrides this)
public_url: ""

# Secret the app uses to log in; it's inside the pairing QR code.
# Generated on first start. Change it to unpair all phones.
api_token: "%s"

# Print the pairing QR code at startup (type "qr" in the console any time).
show_qr: true

# --- Advanced: sign in without the console wizard ---
homeserver: https://matrix.beeper.com
access_token: ""
username: ""
password: ""
recovery_key: ""

# --- Misc ---
# Leave empty to use the Pterodactyl allocation (SERVER_IP:SERVER_PORT).
listen: ""
data_dir: data
device_name: OldBeep (iOS 6)
hide_bridge_bots: true
debug: false
`

func randomHex(n int) string {
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		panic(err)
	}
	return hex.EncodeToString(b)
}

func envOverride(dst *string, key string) {
	if v := strings.TrimSpace(os.Getenv(key)); v != "" {
		*dst = v
	}
}

func LoadConfig() (*Config, error) {
	path := os.Getenv("CONFIG_FILE")
	if path == "" {
		path = "config.yml"
	}
	if _, err := os.Stat(path); errors.Is(err, os.ErrNotExist) {
		if err = os.WriteFile(path, []byte(fmt.Sprintf(configTemplate, randomHex(24))), 0o600); err != nil {
			return nil, fmt.Errorf("couldn't create %s: %w", path, err)
		}
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	cfg := &Config{
		Homeserver:     "https://matrix.beeper.com",
		ShowQR:         true,
		DataDir:        "data",
		DeviceName:     "OldBeep (iOS 6)",
		HideBridgeBots: true,
	}
	if err = yaml.Unmarshal(data, cfg); err != nil {
		return nil, fmt.Errorf("%s is not valid YAML: %w", path, err)
	}
	cfg.Path = path
	cfg.TimelineLimit = 30

	envOverride(&cfg.AccessToken, "ACCESS_TOKEN")
	envOverride(&cfg.RecoveryKey, "RECOVERY_KEY")
	envOverride(&cfg.Homeserver, "HOMESERVER")
	envOverride(&cfg.PublicURL, "PUBLIC_URL")
	envOverride(&cfg.DataDir, "DATA_DIR")

	cfg.ListenAddr = cfg.Listen
	if cfg.ListenAddr == "" {
		ip, port := os.Getenv("SERVER_IP"), os.Getenv("SERVER_PORT")
		if ip == "" {
			ip = "0.0.0.0"
		}
		if port == "" {
			port = "8080"
		}
		cfg.ListenAddr = ip + ":" + port
	}

	if len(cfg.APIToken) < 12 {
		return nil, fmt.Errorf("api_token in %s must be at least 12 random characters", path)
	}
	if err = os.MkdirAll(filepath.Join(cfg.DataDir, "cache"), 0o700); err != nil {
		return nil, err
	}
	// The crypto store's pickle key lives next to the store, generated once,
	// so editing config.yml can never lock you out of your encryption keys.
	keyPath := filepath.Join(cfg.DataDir, "pickle.key")
	if key, err := os.ReadFile(keyPath); err == nil && len(strings.TrimSpace(string(key))) > 0 {
		cfg.PickleKey = strings.TrimSpace(string(key))
	} else {
		cfg.PickleKey = randomHex(32)
		if err = os.WriteFile(keyPath, []byte(cfg.PickleKey), 0o600); err != nil {
			return nil, err
		}
	}
	return cfg, nil
}
