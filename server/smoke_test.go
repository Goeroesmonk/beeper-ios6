package main

import (
	"os"
	"strings"

	"bytes"
	"context"
	"gopkg.in/yaml.v3"
	"image"
	"image/png"
	"net/url"
	"path/filepath"
	"testing"
	"time"
)

func TestStoreAndPoll(t *testing.T) {
	s, err := OpenStore(filepath.Join(t.TempDir(), "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.db.Close() })
	s.SetRoomName("!a:x", "Alice")
	since := s.CurrentSeq()
	go func() {
		time.Sleep(100 * time.Millisecond)
		s.PutMessage(&Message{EventID: "$1", RoomID: "!a:x", Sender: "@a:x", TS: 1000, Kind: "text", Body: "hi", live: true})
	}()
	start := time.Now()
	s.Wait(context.Background(), since, 5*time.Second)
	if time.Since(start) > 2*time.Second {
		t.Fatal("wait did not wake")
	}
	if m := s.MessagesSince(since); len(m) != 1 || m[0].Body != "hi" {
		t.Fatalf("got %+v", m)
	}
	if c := s.Chats(10); len(c) != 1 || c[0].LastText != "hi" || c[0].Name != "Alice" {
		t.Fatalf("chats %+v", c[0])
	}
	s.EditMessage("$1", "hello")
	if m := s.Messages("!a:x", 0, 10); m[0].Body != "hello" || !m[0].Edited {
		t.Fatal("edit")
	}
	// undecryptable then upgrade
	s.PutMessage(&Message{EventID: "$2", RoomID: "!a:x", Sender: "@a:x", TS: 2000, Kind: "undecryptable", raw: []byte("{}"), live: true})
	if !s.PutMessage(&Message{EventID: "$2", RoomID: "!a:x", Sender: "@a:x", TS: 2000, Kind: "text", Body: "decrypted", live: true}) {
		t.Fatal("upgrade")
	}
	if s.PutMessage(&Message{EventID: "$2", RoomID: "!a:x", Kind: "text", Body: "dup", TS: 2000}) {
		t.Fatal("dup accepted")
	}
	if s.Chats(1)[0].LastText != "decrypted" {
		t.Fatal("preview")
	}
}

func TestImageAndPairing(t *testing.T) {
	var buf bytes.Buffer
	png.Encode(&buf, image.NewRGBA(image.Rect(0, 0, 2000, 1000)))
	out, ok := toJPEG(buf.Bytes(), "image/png", true, 320)
	if !ok {
		t.Fatal("convert")
	}
	cfg, _, _ := image.DecodeConfig(bytes.NewReader(out))
	if cfg.Width != 320 || cfg.Height != 160 {
		t.Fatalf("%dx%d", cfg.Width, cfg.Height)
	}
	p := pairingURL(&Config{ListenAddr: "0.0.0.0:8443", APIToken: "secret token&x", PublicURL: "chat.example.com"})
	u, _ := url.Parse(p)
	if u.Scheme != "oldbeep" || u.Query().Get("t") != "secret token&x" || u.Query().Get("u") != "https://chat.example.com" {
		t.Fatal(p)
	}
	t.Log(p)
	if stripReplyFallback("> <@a> hi\n> there\n\nreal") != "real" {
		t.Fatal("fallback")
	}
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
	if err != nil {
		t.Fatal(err)
	}
	if cfg.AccessToken != "syt_abc" || len(cfg.APIToken) != 48 || cfg.ListenAddr != "0.0.0.0:25565" || !cfg.ShowQR || cfg.TuwunelPath != "bin/tuwunel" {
		t.Fatalf("%+v", cfg)
	}
	cfg2, _ := LoadConfig()
	if cfg2.PickleKey != cfg.PickleKey || cfg2.APIToken != cfg.APIToken {
		t.Fatal("secrets not stable")
	}
}

func TestYAMLEditsAndTuwunelConfig(t *testing.T) {
	var doc yaml.Node
	if err := yaml.Unmarshal([]byte("homeserver:\n    address: x\nbridge:\n    permissions:\n        \"*\": relay\n"), &doc); err != nil {
		t.Fatal(err)
	}
	setYAML(&doc, []string{"homeserver", "address"}, "http://127.0.0.1:6167")
	setYAML(&doc, []string{"bridge", "permissions"}, map[string]string{"oldbeep.local": "user"})
	setYAML(&doc, []string{"double_puppet", "secrets"}, map[string]string{"oldbeep.local": "as_token:abc"})
	out, _ := yaml.Marshal(&doc)
	var back map[string]any
	yaml.Unmarshal(out, &back)
	if back["homeserver"].(map[string]any)["address"] != "http://127.0.0.1:6167" {
		t.Fatal(string(out))
	}
	perms := back["bridge"].(map[string]any)["permissions"].(map[string]any)
	if perms["oldbeep.local"] != "user" || perms["*"] != nil {
		t.Fatal(string(out))
	}
	if back["double_puppet"].(map[string]any)["secrets"].(map[string]any)["oldbeep.local"] != "as_token:abc" {
		t.Fatal(string(out))
	}

	s := &Stack{dir: t.TempDir(), secrets: stackSecrets{"a1", "h1", "a2", "h2", "p"}}
	path, err := s.writeTuwunelConfig()
	if err != nil {
		t.Fatal(err)
	}
	data, _ := os.ReadFile(path)
	for _, want := range []string{`server_name = "oldbeep.local"`, `enable = false`, `regex = '^@whatsapp_.*:oldbeep\.local$'`, `regex = '^@me:oldbeep\.local$'`, `port = 6167`} {
		if !strings.Contains(string(data), want) {
			t.Fatalf("missing %s in\n%s", want, data)
		}
	}
}

func TestNormalizePhone(t *testing.T) {
	for in, want := range map[string]string{"+31 6 1234 5678": "+31612345678", "0031612345678": "+31612345678", "+1 (555) 123-4567": "+15551234567"} {
		if got, ok := normalizePhone(in); !ok || got != want {
			t.Errorf("%q → %q", in, got)
		}
	}
	if _, ok := normalizePhone("hello"); ok {
		t.Error("accepted junk")
	}
}

func TestClearChats(t *testing.T) {
	s, err := OpenStore(filepath.Join(t.TempDir(), "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.db.Close() })
	s.PutMessage(&Message{EventID: "$1", RoomID: "!old:x", Sender: "@a:x", TS: 1000, Kind: "text", Body: "old", live: true})
	before := s.CurrentSeq()
	s.ClearChats()
	if n := len(s.Chats(50)); n != 0 {
		t.Fatalf("Chats after ClearChats = %d, want 0", n)
	}
	changed := s.ChatsSince(before)
	if len(changed) != 1 || !changed[0].Hidden {
		t.Fatalf("ChatsSince should report the chat as hidden, got %+v", changed)
	}
	if m := s.Messages("!old:x", 0, 50); len(m) != 0 {
		t.Fatalf("messages should be gone, got %d", len(m))
	}
}
