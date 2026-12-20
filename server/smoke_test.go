package main

import (
	"bytes"
	"context"
	"image"
	"image/png"
	"net/url"
	"path/filepath"
	"testing"
	"time"
)

func TestStoreAndPoll(t *testing.T) {
	s, err := OpenStore(filepath.Join(t.TempDir(), "t.db"))
	if err != nil { t.Fatal(err) }
	t.Cleanup(func() { s.db.Close() })
	s.SetRoomName("!a:x", "Alice")
	since := s.CurrentSeq()
	go func() { time.Sleep(100 * time.Millisecond); s.PutMessage(&Message{EventID: "$1", RoomID: "!a:x", Sender: "@a:x", TS: 1000, Kind: "text", Body: "hi", live: true}) }()
	start := time.Now()
	s.Wait(context.Background(), since, 5*time.Second)
	if time.Since(start) > 2*time.Second { t.Fatal("wait did not wake") }
	if m := s.MessagesSince(since); len(m) != 1 || m[0].Body != "hi" { t.Fatalf("got %+v", m) }
	if c := s.Chats(10); len(c) != 1 || c[0].LastText != "hi" || c[0].Name != "Alice" { t.Fatalf("chats %+v", c[0]) }
	s.EditMessage("$1", "hello")
	if m := s.Messages("!a:x", 0, 10); m[0].Body != "hello" || !m[0].Edited { t.Fatal("edit") }
	// undecryptable then upgrade
	s.PutMessage(&Message{EventID: "$2", RoomID: "!a:x", Sender: "@a:x", TS: 2000, Kind: "undecryptable", raw: []byte("{}"), live: true})
	if !s.PutMessage(&Message{EventID: "$2", RoomID: "!a:x", Sender: "@a:x", TS: 2000, Kind: "text", Body: "decrypted", live: true}) { t.Fatal("upgrade") }
	if s.PutMessage(&Message{EventID: "$2", RoomID: "!a:x", Kind: "text", Body: "dup", TS: 2000}) { t.Fatal("dup accepted") }
	if s.Chats(1)[0].LastText != "decrypted" { t.Fatal("preview") }
}

func TestImageAndPairing(t *testing.T) {
	var buf bytes.Buffer
	png.Encode(&buf, image.NewRGBA(image.Rect(0, 0, 2000, 1000)))
	out, ok := toJPEG(buf.Bytes(), "image/png", true, 320)
	if !ok { t.Fatal("convert") }
	cfg, _, _ := image.DecodeConfig(bytes.NewReader(out))
	if cfg.Width != 320 || cfg.Height != 160 { t.Fatalf("%dx%d", cfg.Width, cfg.Height) }
	p := pairingURL(&Config{ListenAddr: "0.0.0.0:8443", APIToken: "secret token&x", PublicURL: "chat.example.com"})
	u, _ := url.Parse(p)
	if u.Scheme != "oldbeep" || u.Query().Get("t") != "secret token&x" || u.Query().Get("u") != "https://chat.example.com" { t.Fatal(p) }
	t.Log(p)
	if stripReplyFallback("> <@a> hi\n> there\n\nreal") != "real" { t.Fatal("fallback") }
}

func TestConfigFile(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "config.yml")
	t.Setenv("CONFIG_FILE", path)
	t.Setenv("DATA_DIR", filepath.Join(dir, "data"))
	t.Setenv("ACCESS_TOKEN", "")
	if cfg, err := LoadConfig(); err != nil || cfg.AccessToken != "" {
		t.Fatal("first start without login should succeed", err)
	}
	t.Setenv("ACCESS_TOKEN", "syt_abc")
	t.Setenv("SERVER_PORT", "25565")
	cfg, err := LoadConfig()
	if err != nil { t.Fatal(err) }
	if cfg.AccessToken != "syt_abc" || len(cfg.APIToken) != 48 || cfg.ListenAddr != "0.0.0.0:25565" || !cfg.ShowQR || cfg.Homeserver != "https://matrix.beeper.com" {
		t.Fatalf("%+v", cfg)
	}
	cfg2, _ := LoadConfig()
	if cfg2.PickleKey != cfg.PickleKey || cfg2.APIToken != cfg.APIToken { t.Fatal("secrets not stable") }
}
