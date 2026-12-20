package main

import (
	"context"
	"crypto/tls"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/rs/zerolog"
	"github.com/skip2/go-qrcode"
)

const version = "0.1.0"

func main() {
	log := zerolog.New(zerolog.ConsoleWriter{Out: os.Stdout, TimeFormat: "15:04:05", NoColor: os.Getenv("NO_COLOR") != ""}).
		With().Timestamp().Logger()
	if os.Getenv("DEBUG") == "true" {
		log = log.Level(zerolog.DebugLevel)
	} else {
		log = log.Level(zerolog.InfoLevel)
	}
	log.Info().Str("version", version).Msg("OldBeep server starting")

	cfg, err := LoadConfig()
	if err != nil {
		log.Fatal().Err(err).Msg("Config error")
	}
	store, err := OpenStore(filepath.Join(cfg.DataDir, "oldbeep.db"))
	if err != nil {
		log.Fatal().Err(err).Msg("Couldn't open database")
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	bridge, err := NewBridge(cfg, store, log)
	if err != nil {
		log.Fatal().Err(err).Msg("Couldn't create Matrix client")
	}
	if err = bridge.Start(ctx); err != nil {
		log.Fatal().Err(err).Msg("Couldn't start Matrix client")
	}

	api := &API{cfg: cfg, bridge: bridge, store: store}
	srv := &http.Server{
		Addr:              cfg.ListenAddr,
		Handler:           api.Handler(),
		ReadHeaderTimeout: 15 * time.Second,
		IdleTimeout:       120 * time.Second,
	}
	useTLS := cfg.TLSCert != "" && cfg.TLSKey != ""
	if useTLS {
		srv.TLSConfig = legacyTLSConfig()
	}

	ln, err := net.Listen("tcp", cfg.ListenAddr)
	if err != nil {
		log.Fatal().Err(err).Msg("Couldn't listen")
	}
	go func() {
		if useTLS {
			err = srv.ServeTLS(ln, cfg.TLSCert, cfg.TLSKey)
		} else {
			err = srv.Serve(ln)
		}
		if err != nil && err != http.ErrServerClosed {
			log.Fatal().Err(err).Msg("HTTP server failed")
		}
	}()

	pairURL := pairingURL(cfg, useTLS)
	showPairing(cfg, pairURL, log)
	// Pterodactyl watches for this line to mark the server as online.
	log.Info().Str("addr", cfg.ListenAddr).Bool("tls", useTLS).Msg("OldBeep is listening")

	go consoleCommands(cfg, pairURL, log)

	<-ctx.Done()
	log.Info().Msg("Shutting down")
	shutdownCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	srv.Shutdown(shutdownCtx)
	if bridge.crypto != nil {
		bridge.crypto.Close()
	}
}

// legacyTLSConfig allows the CBC cipher suites iOS 6's Secure Transport
// supports (it has no AES-GCM or ChaCha20), on top of the modern ones.
func legacyTLSConfig() *tls.Config {
	return &tls.Config{
		MinVersion: tls.VersionTLS10,
		CipherSuites: []uint16{
			tls.TLS_ECDHE_ECDSA_WITH_AES_128_GCM_SHA256,
			tls.TLS_ECDHE_RSA_WITH_AES_128_GCM_SHA256,
			tls.TLS_ECDHE_ECDSA_WITH_AES_256_GCM_SHA384,
			tls.TLS_ECDHE_RSA_WITH_AES_256_GCM_SHA384,
			tls.TLS_ECDHE_ECDSA_WITH_CHACHA20_POLY1305_SHA256,
			tls.TLS_ECDHE_RSA_WITH_CHACHA20_POLY1305_SHA256,
			tls.TLS_ECDHE_RSA_WITH_AES_128_CBC_SHA256,
			tls.TLS_ECDHE_ECDSA_WITH_AES_128_CBC_SHA256,
			tls.TLS_ECDHE_RSA_WITH_AES_128_CBC_SHA,
			tls.TLS_ECDHE_RSA_WITH_AES_256_CBC_SHA,
			tls.TLS_ECDHE_ECDSA_WITH_AES_128_CBC_SHA,
			tls.TLS_ECDHE_ECDSA_WITH_AES_256_CBC_SHA,
			tls.TLS_RSA_WITH_AES_128_CBC_SHA,
			tls.TLS_RSA_WITH_AES_256_CBC_SHA,
		},
	}
}

// pairingURL builds the oldbeep:// link the iOS app reads from the QR code.
func pairingURL(cfg *Config, useTLS bool) string {
	base := strings.TrimRight(env("PUBLIC_URL", ""), "/")
	if base == "" {
		host, port, _ := net.SplitHostPort(cfg.ListenAddr)
		if host == "" || host == "0.0.0.0" || host == "::" {
			host = outboundIP()
		}
		scheme := "http"
		if useTLS {
			scheme = "https"
		}
		base = fmt.Sprintf("%s://%s", scheme, net.JoinHostPort(host, port))
	}
	q := url.Values{}
	q.Set("u", base)
	q.Set("t", cfg.APIToken)
	return "oldbeep://pair?" + q.Encode()
}

func outboundIP() string {
	conn, err := net.Dial("udp", "1.1.1.1:80")
	if err != nil {
		return "127.0.0.1"
	}
	defer conn.Close()
	return conn.LocalAddr().(*net.UDPAddr).IP.String()
}

func showPairing(cfg *Config, pairURL string, log zerolog.Logger) {
	qr, err := qrcode.New(pairURL, qrcode.Medium)
	if err != nil {
		log.Error().Err(err).Msg("Couldn't make pairing QR code")
		return
	}
	pngPath := filepath.Join(cfg.DataDir, "pair.png")
	if err = qr.WriteFile(512, pngPath); err == nil {
		log.Info().Str("file", pngPath).Msg("Pairing QR code saved")
	}
	if env("SHOW_QR", "true") == "false" {
		log.Info().Msg("Type 'qr' in the console to show the pairing QR code")
		return
	}
	// Half-block rendering keeps it small enough for the Pterodactyl console.
	// Inverted so it reads as dark-on-light on dark terminals.
	fmt.Println()
	fmt.Println("Scan this with OldBeep on your iPhone (Settings → Scan QR code):")
	fmt.Println(qr.ToSmallString(true))
	u, _ := url.Parse(pairURL)
	fmt.Printf("Or enter manually:  server = %s\n\n", u.Query().Get("u"))
}

// consoleCommands reads lines typed into the Pterodactyl console.
func consoleCommands(cfg *Config, pairURL string, log zerolog.Logger) {
	buf := make([]byte, 256)
	for {
		n, err := os.Stdin.Read(buf)
		if err != nil {
			return
		}
		switch strings.TrimSpace(string(buf[:n])) {
		case "qr", "pair":
			os.Setenv("SHOW_QR", "true")
			showPairing(cfg, pairURL, log)
		case "help":
			fmt.Println("Commands: qr (show pairing code), help")
		}
	}
}
