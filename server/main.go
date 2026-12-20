package main

import (
	"bufio"
	"context"
	"errors"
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

const version = "0.2.0"

type App struct {
	cfg   *Config
	store *Store
	log   zerolog.Logger
	api   *API
	ctx   context.Context

	// console login wizard state
	loginRequest string
}

func main() {
	log := zerolog.New(zerolog.ConsoleWriter{Out: os.Stdout, TimeFormat: "15:04:05", NoColor: os.Getenv("NO_COLOR") != ""}).
		With().Timestamp().Logger()
	log.Info().Str("version", version).Msg("OldBeep server starting")

	cfg, err := LoadConfig()
	if err != nil {
		log.Fatal().Err(err).Msg("Config error")
	}
	if cfg.Debug {
		log = log.Level(zerolog.DebugLevel)
	} else {
		log = log.Level(zerolog.InfoLevel)
	}
	store, err := OpenStore(filepath.Join(cfg.DataDir, "oldbeep.db"))
	if err != nil {
		log.Fatal().Err(err).Msg("Couldn't open database")
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	app := &App{cfg: cfg, store: store, log: log, ctx: ctx}
	app.api = &API{cfg: cfg, store: store}
	srv := &http.Server{
		Addr:              cfg.ListenAddr,
		Handler:           app.api.Handler(),
		ReadHeaderTimeout: 15 * time.Second,
		IdleTimeout:       120 * time.Second,
	}
	ln, err := net.Listen("tcp", cfg.ListenAddr)
	if err != nil {
		log.Fatal().Err(err).Msg("Couldn't listen")
	}
	go func() {
		if err := srv.Serve(ln); err != nil && err != http.ErrServerClosed {
			log.Fatal().Err(err).Msg("HTTP server failed")
		}
	}()
	// Pterodactyl watches for this line to mark the server as online.
	log.Info().Str("addr", cfg.ListenAddr).Msg("OldBeep is listening")

	if sess := app.credentials(); sess != nil || cfg.Username != "" {
		if err := app.startBridge(sess); err != nil {
			log.Error().Err(err).Msg("Couldn't connect to Beeper")
		}
	} else {
		app.printWelcome()
	}

	go app.console()

	<-ctx.Done()
	log.Info().Msg("Shutting down")
	shutdownCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	srv.Shutdown(shutdownCtx)
	if b := app.api.bridge.Load(); b != nil && b.crypto != nil {
		b.crypto.Close()
	}
}

// credentials returns the login to use: config access_token, else the
// session saved by the console wizard.
func (a *App) credentials() *Session {
	if a.cfg.AccessToken != "" {
		return &Session{Homeserver: a.cfg.Homeserver, AccessToken: a.cfg.AccessToken}
	}
	return loadSession(a.cfg)
}

func (a *App) startBridge(sess *Session) error {
	b, err := NewBridge(a.cfg, sess, a.store, a.log)
	if err != nil {
		return err
	}
	if err = b.Start(a.ctx); err != nil {
		return err
	}
	a.api.bridge.Store(b)
	a.showPairing(false)
	return nil
}

func (a *App) printWelcome() {
	fmt.Println()
	fmt.Println("==============================================================")
	fmt.Println(" Welcome to OldBeep! Sign in to Beeper by typing here:")
	fmt.Println()
	fmt.Println("     login you@example.com")
	fmt.Println()
	fmt.Println(" Beeper emails you a code; type it here when asked.")
	fmt.Println("==============================================================")
	fmt.Println()
}

// pairingURL builds the oldbeep:// link the iOS app reads from the QR code.
func pairingURL(cfg *Config) string {
	base := strings.TrimRight(cfg.PublicURL, "/")
	if base == "" {
		host, port, _ := net.SplitHostPort(cfg.ListenAddr)
		if host == "" || host == "0.0.0.0" || host == "::" {
			host = outboundIP()
		}
		base = "http://" + net.JoinHostPort(host, port)
	} else if !strings.Contains(base, "://") {
		base = "https://" + base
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

func (a *App) showPairing(force bool) {
	pairURL := pairingURL(a.cfg)
	qr, err := qrcode.New(pairURL, qrcode.Medium)
	if err != nil {
		a.log.Error().Err(err).Msg("Couldn't make pairing QR code")
		return
	}
	pngPath := filepath.Join(a.cfg.DataDir, "pair.png")
	_ = qr.WriteFile(512, pngPath)
	if !a.cfg.ShowQR && !force {
		a.log.Info().Msg("Type 'qr' to show the pairing QR code")
		return
	}
	u, _ := url.Parse(pairURL)
	server := u.Query().Get("u")
	fmt.Println()
	fmt.Println("Scan this with OldBeep on your iPhone (Connect → Scan QR code):")
	fmt.Println(qr.ToSmallString(true))
	fmt.Printf("Server: %s   (also saved as %s)\n", server, pngPath)
	if strings.HasPrefix(server, "http://") {
		fmt.Println("Tip: put this behind an HTTPS reverse proxy and set the Public URL on the Startup tab.")
	}
	fmt.Println()
}

// console handles commands typed into the Pterodactyl console.
func (a *App) console() {
	sc := bufio.NewScanner(os.Stdin)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" {
			continue
		}
		cmd, arg, _ := strings.Cut(line, " ")
		arg = strings.TrimSpace(arg)
		switch strings.ToLower(cmd) {
		case "help", "?":
			fmt.Println("Commands:")
			fmt.Println("  login <email>      sign in to Beeper (you'll get a code by email)")
			fmt.Println("  code <123456>      enter the emailed code (or just type the code)")
			fmt.Println("  recovery <key>     your Beeper recovery key, so older messages decrypt")
			fmt.Println("  qr                 show the pairing QR code")
			fmt.Println("  status             show connection status")
			fmt.Println("  logout             sign out and delete local data")
		case "login":
			a.cmdLogin(arg)
		case "code":
			a.cmdCode(arg)
		case "recovery":
			a.cmdRecovery(arg)
		case "qr", "pair":
			if a.api.bridge.Load() == nil {
				fmt.Println("Sign in first: login you@example.com")
			} else {
				a.showPairing(true)
			}
		case "status":
			a.cmdStatus()
		case "logout":
			a.cmdLogout()
		default:
			if a.loginRequest != "" && isDigits(line) {
				a.cmdCode(line)
			} else {
				fmt.Println("Unknown command. Type 'help'.")
			}
		}
	}
}

func isDigits(s string) bool {
	for _, r := range s {
		if r < '0' || r > '9' {
			return false
		}
	}
	return s != ""
}

func (a *App) cmdLogin(email string) {
	if a.api.bridge.Load() != nil {
		fmt.Println("Already signed in. Type 'logout' first to switch accounts.")
		return
	}
	if !strings.Contains(email, "@") {
		fmt.Println("Usage: login you@example.com")
		return
	}
	ctx, cancel := context.WithTimeout(a.ctx, 30*time.Second)
	defer cancel()
	req, err := beeperStartLogin(ctx, a.cfg.Homeserver, email)
	if err != nil {
		fmt.Println("Couldn't start login:", err)
		return
	}
	a.loginRequest = req
	fmt.Printf("Beeper sent a code to %s. Type the code here:\n", email)
}

func (a *App) cmdCode(code string) {
	code = strings.ReplaceAll(code, " ", "")
	if a.loginRequest == "" {
		fmt.Println("Type 'login you@example.com' first.")
		return
	}
	ctx, cancel := context.WithTimeout(a.ctx, 30*time.Second)
	defer cancel()
	sess, err := beeperFinishLogin(ctx, a.cfg.Homeserver, a.loginRequest, code, a.cfg.DeviceName)
	if err != nil {
		var ae *apiError
		if errors.As(err, &ae) && ae.Status == 403 && ae.Retries > 0 {
			fmt.Printf("Wrong code, try again (%d tries left):\n", ae.Retries)
			return
		}
		a.loginRequest = ""
		fmt.Println("Login failed:", err, "- type 'login <email>' to try again.")
		return
	}
	a.loginRequest = ""
	// A new device means a new encryption identity: clear any old one.
	for _, f := range []string{"crypto.db", "crypto.db-wal", "crypto.db-shm"} {
		os.Remove(filepath.Join(a.cfg.DataDir, f))
	}
	if err = saveSession(a.cfg, sess); err != nil {
		fmt.Println("Couldn't save login:", err)
		return
	}
	fmt.Printf("Signed in as %s. Connecting…\n", sess.UserID)
	if err = a.startBridge(sess); err != nil {
		fmt.Println("Couldn't connect:", err)
		return
	}
	fmt.Println()
	fmt.Println("Last step (recommended): type  recovery <your Beeper recovery key>")
	fmt.Println("You find it in Beeper → Settings → Security. It lets OldBeep read older encrypted messages.")
}

func (a *App) cmdRecovery(key string) {
	b := a.api.bridge.Load()
	if b == nil {
		fmt.Println("Sign in first: login you@example.com")
		return
	}
	if strings.TrimSpace(key) == "" {
		fmt.Println("Usage: recovery EsTx xxxx xxxx ...")
		return
	}
	fmt.Println("Checking recovery key and restoring message keys (can take a few minutes)…")
	go b.setupRecovery(a.ctx, key)
}

func (a *App) cmdStatus() {
	b := a.api.bridge.Load()
	if b == nil {
		fmt.Println("Not signed in. Type: login you@example.com")
		return
	}
	fmt.Printf("Signed in as %s (device %s)\n", b.cli.UserID, b.cli.DeviceID)
	fmt.Printf("Synced: %v   Verified: %v   History keys restored: %v\n", b.synced.Load(), b.verified.Load(), b.backupRestored.Load())
	if e, _ := b.lastSyncError.Load().(string); e != "" {
		fmt.Println("Last sync error:", e)
	}
	fmt.Println("Phone connects to:", strings.SplitN(strings.TrimPrefix(pairingURL(a.cfg), "oldbeep://pair?"), "&", 2)[0])
}

func (a *App) cmdLogout() {
	if b := a.api.bridge.Load(); b != nil {
		ctx, cancel := context.WithTimeout(a.ctx, 10*time.Second)
		b.cli.Logout(ctx)
		cancel()
	}
	for _, f := range []string{"session.json", "crypto.db", "crypto.db-wal", "crypto.db-shm", "oldbeep.db", "oldbeep.db-wal", "oldbeep.db-shm", "pair.png"} {
		os.Remove(filepath.Join(a.cfg.DataDir, f))
	}
	os.RemoveAll(filepath.Join(a.cfg.DataDir, "cache"))
	fmt.Println("Signed out and local data deleted. Stopping; start the server again to sign in.")
	os.Exit(0)
}
