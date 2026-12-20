package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"image"
	_ "image/gif"
	"image/jpeg"
	_ "image/png"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"golang.org/x/image/draw"
	_ "golang.org/x/image/webp"

	"maunium.net/go/mautrix/crypto/attachment"
	"maunium.net/go/mautrix/event"
	"maunium.net/go/mautrix/id"
)

// FetchMedia downloads (and decrypts) the attachment of a message and
// converts it into something iOS 6 can show: JPEG for images (WebP, big
// PNGs...), and AAC/M4A for Opus voice notes when ffmpeg is available.
func (b *Bridge) FetchMedia(ctx context.Context, eventID string, thumb bool, maxDim int) (data []byte, mime string, name string, err error) {
	md, ok := b.store.MediaFor(eventID)
	if !ok {
		return nil, "", "", fmt.Errorf("no media")
	}
	if maxDim <= 0 || maxDim > 2048 {
		maxDim = 640
	}
	cacheKey := sha256.Sum256([]byte(fmt.Sprintf("%s|%v|%d", eventID, thumb, maxDim)))
	cachePath := filepath.Join(b.cfg.DataDir, "cache", hex.EncodeToString(cacheKey[:12]))
	if cached, err := os.ReadFile(cachePath); err == nil {
		meta, _ := os.ReadFile(cachePath + ".type")
		return cached, string(meta), md.Name, nil
	}

	uri, err := id.ParseContentURI(md.URL)
	if err != nil {
		return nil, "", "", err
	}
	data, err = b.cli.DownloadBytes(ctx, uri)
	if err != nil {
		return nil, "", "", err
	}
	if len(md.File) > 0 {
		var ef attachment.EncryptedFile
		if err = json.Unmarshal(md.File, &ef); err != nil {
			return nil, "", "", err
		}
		if err = ef.PrepareForDecryption(); err != nil {
			return nil, "", "", err
		}
		if err = ef.DecryptInPlace(data); err != nil {
			return nil, "", "", err
		}
	}
	mime = md.Mime
	if mime == "" {
		mime = sniffMime(data)
	}

	switch {
	case strings.HasPrefix(mime, "image/"):
		if conv, ok := toJPEG(data, mime, thumb, maxDim); ok {
			data, mime = conv, "image/jpeg"
		}
	case strings.HasPrefix(mime, "audio/") && !strings.Contains(mime, "mp4") && !strings.Contains(mime, "aac") && !strings.Contains(mime, "mpeg"):
		if conv, err := transcodeAudio(ctx, data); err == nil {
			data, mime = conv, "audio/mp4"
		}
	}
	_ = os.WriteFile(cachePath, data, 0o600)
	_ = os.WriteFile(cachePath+".type", []byte(mime), 0o600)
	return data, mime, md.Name, nil
}

func sniffMime(data []byte) string {
	switch {
	case bytes.HasPrefix(data, []byte{0xFF, 0xD8}):
		return "image/jpeg"
	case bytes.HasPrefix(data, []byte("\x89PNG")):
		return "image/png"
	case len(data) > 12 && string(data[0:4]) == "RIFF" && string(data[8:12]) == "WEBP":
		return "image/webp"
	case bytes.HasPrefix(data, []byte("GIF8")):
		return "image/gif"
	case bytes.HasPrefix(data, []byte("OggS")):
		return "audio/ogg"
	}
	return "application/octet-stream"
}

func toJPEG(data []byte, mime string, thumb bool, maxDim int) ([]byte, bool) {
	needsConvert := thumb || mime == "image/webp" || len(data) > 1_500_000
	if !needsConvert {
		return nil, false
	}
	img, _, err := image.Decode(bytes.NewReader(data))
	if err != nil {
		return nil, false
	}
	limit := 1600
	if thumb {
		limit = maxDim
	}
	bnd := img.Bounds()
	w, h := bnd.Dx(), bnd.Dy()
	if w > limit || h > limit {
		if w >= h {
			h = h * limit / w
			w = limit
		} else {
			w = w * limit / h
			h = limit
		}
	}
	dst := image.NewRGBA(image.Rect(0, 0, max(w, 1), max(h, 1)))
	// White background so transparent stickers don't turn black.
	draw.Draw(dst, dst.Bounds(), image.White, image.Point{}, draw.Src)
	draw.CatmullRom.Scale(dst, dst.Bounds(), img, bnd, draw.Over, nil)
	var out bytes.Buffer
	if jpeg.Encode(&out, dst, &jpeg.Options{Quality: 78}) != nil {
		return nil, false
	}
	return out.Bytes(), true
}

// transcodeAudio converts e.g. WhatsApp Opus voice notes to AAC, which iOS 6
// can play. Needs ffmpeg on PATH; without it the original is served.
func transcodeAudio(ctx context.Context, data []byte) ([]byte, error) {
	ff, err := exec.LookPath("ffmpeg")
	if err != nil {
		return nil, err
	}
	tmp, err := os.MkdirTemp("", "oldbeep-audio")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(tmp)
	in, out := filepath.Join(tmp, "in"), filepath.Join(tmp, "out.m4a")
	if err = os.WriteFile(in, data, 0o600); err != nil {
		return nil, err
	}
	cmd := exec.CommandContext(ctx, ff, "-y", "-loglevel", "error", "-i", in, "-c:a", "aac", "-b:a", "64k", out)
	if err = cmd.Run(); err != nil {
		return nil, err
	}
	return os.ReadFile(out)
}

// SendImage uploads a JPEG from the phone, encrypting it first if the room
// is end-to-end encrypted.
func (b *Bridge) SendImage(ctx context.Context, roomID string, data []byte, caption string) (string, error) {
	rid := id.RoomID(roomID)
	cfg, _, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil {
		return "", fmt.Errorf("not a valid image: %w", err)
	}
	mime := sniffMime(data)
	content := &event.MessageEventContent{
		MsgType:  event.MsgImage,
		Body:     "photo.jpg",
		FileName: "photo.jpg",
		Info:     &event.FileInfo{MimeType: mime, Width: cfg.Width, Height: cfg.Height, Size: len(data)},
	}
	if caption != "" {
		content.Body = caption
	}
	encrypted, _ := b.cli.StateStore.IsEncrypted(ctx, rid)
	uploadMime := mime
	var ef *attachment.EncryptedFile
	if encrypted {
		ef = attachment.NewEncryptedFile()
		ef.EncryptInPlace(data)
		uploadMime = "application/octet-stream"
	}
	up, err := b.cli.UploadBytes(ctx, data, uploadMime)
	if err != nil {
		return "", err
	}
	if ef != nil {
		content.File = &event.EncryptedFileInfo{EncryptedFile: *ef, URL: up.ContentURI.CUString()}
	} else {
		content.URL = up.ContentURI.CUString()
	}
	resp, err := b.cli.SendMessageEvent(ctx, rid, event.EventMessage, content)
	if err != nil {
		return "", err
	}
	return resp.EventID.String(), nil
}
