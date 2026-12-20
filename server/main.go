package main

import (
	"bufio"
	"context"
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

const version = "0.3.3"

type App struct {
	cfg   *Config
	store *Store
	log   zerolog.Logger
	api   *API
	stack *Stack // nil when using an external homeserver
	ctx   context.Context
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

	go app.console()
	if err := app.boot(); err != nil {
		log.Error().Err(err).Msg("Startup failed")
	}

	<-ctx.Done()
	log.Info().Msg("Shutting down")
	shutdownCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	srv.Shutdown(shutdownCtx)
	if b := app.api.bridge.Load(); b != nil && b.crypto != nil {
		b.crypto.Close()
	}
	time.Sleep(2 * time.Second) // let the homeserver and bridge stop cleanly
}

// boot starts the homeserver + WhatsApp bridge (or connects to an external
// homeserver), then the Matrix client.
func (a *App) boot() error {
	var sess *Session
	if a.cfg.AccessToken != "" && a.cfg.Homeserver != "" {
		sess = &Session{Homeserver: a.cfg.Homeserver, AccessToken: a.cfg.AccessToken}
	} else {
		stack, err := NewStack(a.cfg, a.log)
		if err != nil {
			return err
		}
		a.stack = stack
		if sess, err = stack.Start(a.ctx); err != nil {
			return err
		}
	}
	b, err := NewBridge(a.cfg, sess, a.store, a.log)
	if err != nil {
		return err
	}
	if err = b.Start(a.ctx); err != nil {
		return err
	}
	a.api.bridge.Store(b)

	if a.stack != nil {
		ctx, cancel := context.WithTimeout(a.ctx, 30*time.Second)
		logins, err := a.stack.WhatsAppLogins(ctx)
		cancel()
		if err == nil && len(logins) == 0 {
			fmt.Println()
			fmt.Println("==============================================================")
			fmt.Println(" WhatsApp isn't linked yet. On your phone open WhatsApp →")
			fmt.Println(" Settings → Linked devices → Link a device, and scan the QR")
			fmt.Println(" code below.")
			fmt.Println()
			fmt.Println(" Can't scan? Type your number to get a code instead:")
			fmt.Println("     whatsapp +<country code><number>   e.g. whatsapp +15551234567")
			fmt.Println("==============================================================")
			go a.linkWhatsApp("")
			return nil
		} else if err != nil {
			a.log.Warn().Err(err).Msg("Couldn't ask the bridge for its WhatsApp login")
		}
	}
	a.showPairing(false)
	return nil
}

func (a *App) linkWhatsApp(phone string) {
	if a.stack == nil {
		fmt.Println("Not using the built-in WhatsApp bridge.")
		return
	}
	ctx, cancel := context.WithTimeout(a.ctx, 10*time.Minute)
	defer cancel()
	id, err := a.stack.LinkWhatsApp(ctx, phone, func(kind, data string) {
		fmt.Println()
		if kind == "code" {
			fmt.Println("==============================================================")
			fmt.Printf(" Your WhatsApp link code:   %s\n", data)
			fmt.Println()
			fmt.Println(" On your phone: WhatsApp → Settings → Linked devices →")
			fmt.Println(" Link a device → \"Link with phone number instead\", and")
			fmt.Println(" type the code above.")
			fmt.Println("==============================================================")
			return
		}
		qr, err := qrcode.New(data, qrcode.Low)
		if err != nil {
			fmt.Println("Couldn't draw the QR code:", err)
			return
		}
		fmt.Println("Scan with WhatsApp → Linked devices → Link a device (refreshes every ~20s):")
		fmt.Println(qr.ToSmallString(true))
		fmt.Println("Can't scan it? Type  whatsapp <your phone number>  to get a code instead.")
	})
	if err != nil {
		fmt.Println("WhatsApp linking stopped:", err, "- type 'whatsapp' to try again.")
		return
	}
	if id != "" {
		uctx, ucancel := context.WithTimeout(a.ctx, 30*time.Second)
		if n, err := a.stack.UnlinkWhatsApp(uctx, id); err != nil {
			a.log.Warn().Err(err).Msg("Couldn't unlink the previous WhatsApp account")
		} else if n > 0 {
			fmt.Println("Unlinked the previous WhatsApp account; its chats are being removed.")
		}
		ucancel()
	}
	fmt.Printf("\nWhatsApp linked (%s). Your chats are being synced.\n", id)
	a.showPairing(true)
}

// normalizePhone turns "+1 (555) 123-4567" or "0015551234567" into "+15551234567".
func normalizePhone(s string) (string, bool) {
	var digits strings.Builder
	for _, r := range s {
		if r >= '0' && r <= '9' {
			digits.WriteRune(r)
		}
	}
	d := strings.TrimPrefix(digits.String(), "00")
	if len(d) < 8 || len(d) > 15 {
		return "", false
	}
	return "+" + d, true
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
		a.log.Info().Msg("Type 'qr' to show the iPhone pairing QR code")
		return
	}
	u, _ := url.Parse(pairURL)
	server := u.Query().Get("u")
	fmt.Println()
	fmt.Println("iPhone pairing: scan this with OldBeep (Connect → Scan QR code):")
	fmt.Println(qr.ToSmallString(true))
	fmt.Println("Or type it in the app (Connect → Enter manually):")
	fmt.Printf("  Server: %s\n", server)
	fmt.Printf("  Token:  %s\n", a.cfg.APIToken)
	fmt.Printf("(QR also saved as %s. Keep the token secret.)\n", pngPath)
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
		cmd, arg, _ := strings.Cut(line, " ")
		cmd = strings.ToLower(cmd)
		switch cmd {
		case "":
		case "help", "?":
			fmt.Println("Commands:")
			fmt.Println("  whatsapp           link WhatsApp with a QR code")
			fmt.Println("  whatsapp <number>  link WhatsApp with a code instead (e.g. whatsapp +15551234567)")
			fmt.Println("  qr                 show the iPhone pairing QR code and token")
			fmt.Println("  status             show what's connected")
			fmt.Println("  unlink             unlink WhatsApp from this server")
		case "whatsapp", "link":
			phone := ""
			if strings.TrimSpace(arg) != "" {
				var ok bool
				if phone, ok = normalizePhone(arg); !ok {
					fmt.Println("That doesn't look like a phone number. Use the full number with country code, e.g. whatsapp +15551234567")
					continue
				}
				fmt.Printf("Asking WhatsApp for a link code for %s…\n", phone)
			}
			go a.linkWhatsApp(phone)
		case "qr", "pair":
			a.showPairing(true)
		case "status":
			a.cmdStatus()
		case "unlink":
			a.cmdUnlink()
		default:
			fmt.Println("Unknown command. Type 'help'.")
		}
	}
}

func (a *App) cmdStatus() {
	b := a.api.bridge.Load()
	if b == nil {
		fmt.Println("Still starting up…")
		return
	}
	fmt.Printf("Matrix account: %s   synced: %v\n", b.cli.UserID, b.synced.Load())
	if e, _ := b.lastSyncError.Load().(string); e != "" {
		fmt.Println("Last sync error:", e)
	}
	if a.stack != nil {
		ctx, cancel := context.WithTimeout(a.ctx, 15*time.Second)
		logins, err := a.stack.WhatsAppLogins(ctx)
		cancel()
		switch {
		case err != nil:
			fmt.Println("WhatsApp bridge: not answering:", err)
		case len(logins) == 0:
			fmt.Println("WhatsApp: not linked (type 'whatsapp')")
		default:
			fmt.Println("WhatsApp: linked as", strings.Join(logins, ", "))
		}
	}
	u, _ := url.Parse(pairingURL(a.cfg))
	fmt.Println("Phones connect to:", u.Query().Get("u"))
}

func (a *App) cmdUnlink() {
	if a.stack == nil {
		fmt.Println("Not using the built-in WhatsApp bridge.")
		return
	}
	ctx, cancel := context.WithTimeout(a.ctx, 30*time.Second)
	defer cancel()
	if _, err := a.stack.UnlinkWhatsApp(ctx, ""); err != nil {
		fmt.Println("Couldn't unlink:", err)
		return
	}
	if b := a.api.bridge.Load(); b != nil {
		n, err := b.LeaveAllChats(ctx)
		if err != nil {
			a.log.Warn().Err(err).Msg("Couldn't leave every old chat")
		}
		fmt.Printf("Removed %d old chats.\n", n)
	}
	fmt.Println("WhatsApp unlinked. Type 'whatsapp' to link again.")
}
