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
	p := pairingURL(&Config{ListenAddr: "0.0.0.0:8443", APIToken: "secret token&x"}, true)
	u, _ := url.Parse(p)
	if u.Scheme != "oldbeep" || u.Query().Get("t") != "secret token&x" { t.Fatal(p) }
	t.Log(p)
	if stripReplyFallback("> <@a> hi\n> there\n\nreal") != "real" { t.Fatal("fallback") }
}
