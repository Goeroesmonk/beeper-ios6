package main

import (
	"context"
	"crypto/subtle"
	"encoding/json"
	"io"
	"net/http"
	"strconv"
	"strings"
	"sync/atomic"
	"time"
)

type API struct {
	cfg    *Config
	bridge atomic.Pointer[Bridge] // nil until signed in to Beeper
	store  *Store
}

func (a *API) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/status", a.status)
	mux.HandleFunc("GET /api/chats", a.chats)
	mux.HandleFunc("GET /api/chats/{room}/messages", a.messages)
	mux.HandleFunc("POST /api/chats/{room}/send", a.send)
	mux.HandleFunc("POST /api/chats/{room}/image", a.sendImage)
	mux.HandleFunc("POST /api/chats/{room}/read", a.read)
	mux.HandleFunc("GET /api/poll", a.poll)
	mux.HandleFunc("GET /api/media/{event}", a.media)
	mux.HandleFunc("GET /", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		io.WriteString(w, "OldBeep server is running. Pair the iOS app by scanning the QR code from the server console.\n")
	})
	return a.auth(mux)
}

func (a *API) auth(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, "/api/") {
			tok := strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
			if tok == "" {
				tok = r.URL.Query().Get("token")
			}
			if subtle.ConstantTimeCompare([]byte(tok), []byte(a.cfg.APIToken)) != 1 {
				writeJSON(w, 401, map[string]string{"error": "bad token"})
				return
			}
			if a.bridge.Load() == nil {
				writeJSON(w, 503, map[string]string{"error": "The server isn't signed in to Beeper yet. Type 'login you@example.com' in the server console."})
				return
			}
		}
		next.ServeHTTP(w, r)
	})
}

func writeJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(code)
	json.NewEncoder(w).Encode(v)
}

func intParam(r *http.Request, name string, def int) int {
	if v, err := strconv.Atoi(r.URL.Query().Get(name)); err == nil {
		return v
	}
	return def
}

func (a *API) status(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, 200, map[string]any{
		"user_id":         a.bridge.Load().cli.UserID,
		"device_id":       a.bridge.Load().cli.DeviceID,
		"synced":          a.bridge.Load().synced.Load(),
		"verified":        a.bridge.Load().verified.Load(),
		"backup_restored": a.bridge.Load().backupRestored.Load(),
		"sync_error":      a.bridge.Load().lastSyncError.Load(),
		"seq":             a.store.CurrentSeq(),
	})
}

func (a *API) chats(w http.ResponseWriter, r *http.Request) {
	seq := a.store.CurrentSeq()
	writeJSON(w, 200, map[string]any{"seq": seq, "chats": a.store.Chats(min(intParam(r, "limit", 100), 500))})
}

func (a *API) messages(w http.ResponseWriter, r *http.Request) {
	room := r.PathValue("room")
	before := int64(intParam(r, "before", 0))
	limit := min(max(intParam(r, "limit", 30), 1), 100)
	if a.store.CountBefore(room, before) < limit {
		ctx, cancel := context.WithTimeout(r.Context(), 20*time.Second)
		if err := a.bridge.Load().Backfill(ctx, room, limit); err != nil {
			a.bridge.Load().log.Warn().Err(err).Str("room", room).Msg("Backfill failed")
		}
		cancel()
	}
	ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
	a.bridge.Load().retryUndecryptable(ctx, room, 50)
	cancel()
	msgs := a.store.Messages(room, before, limit)
	_, done := a.store.PrevBatch(room)
	writeJSON(w, 200, map[string]any{"messages": msgs, "more": !done || len(msgs) == limit, "chat": a.store.Chat(room)})
}

func (a *API) send(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Text    string `json:"text"`
		ReplyTo string `json:"reply_to"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 64<<10)).Decode(&req); err != nil || strings.TrimSpace(req.Text) == "" {
		writeJSON(w, 400, map[string]string{"error": "text required"})
		return
	}
	evtID, err := a.bridge.Load().SendText(r.Context(), r.PathValue("room"), req.Text, req.ReplyTo)
	if err != nil {
		writeJSON(w, 502, map[string]string{"error": err.Error()})
		return
	}
	writeJSON(w, 200, map[string]string{"event_id": evtID})
}

func (a *API) sendImage(w http.ResponseWriter, r *http.Request) {
	data, err := io.ReadAll(io.LimitReader(r.Body, 20<<20))
	if err != nil || len(data) == 0 {
		writeJSON(w, 400, map[string]string{"error": "image body required"})
		return
	}
	evtID, err := a.bridge.Load().SendImage(r.Context(), r.PathValue("room"), data, r.URL.Query().Get("caption"))
	if err != nil {
		writeJSON(w, 502, map[string]string{"error": err.Error()})
		return
	}
	writeJSON(w, 200, map[string]string{"event_id": evtID})
}

func (a *API) read(w http.ResponseWriter, r *http.Request) {
	if err := a.bridge.Load().MarkRead(r.Context(), r.PathValue("room")); err != nil {
		writeJSON(w, 502, map[string]string{"error": err.Error()})
		return
	}
	writeJSON(w, 200, map[string]bool{"ok": true})
}

// poll is a long-poll: it returns as soon as anything changed after `since`,
// or after `timeout` seconds with no changes.
func (a *API) poll(w http.ResponseWriter, r *http.Request) {
	since := int64(intParam(r, "since", 0))
	timeout := time.Duration(min(max(intParam(r, "timeout", 25), 1), 55)) * time.Second
	a.store.Wait(r.Context(), since, timeout)
	seq := a.store.CurrentSeq()
	writeJSON(w, 200, map[string]any{
		"seq":      seq,
		"chats":    a.store.ChatsSince(since),
		"messages": a.store.MessagesSince(since),
	})
}

func (a *API) media(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 60*time.Second)
	defer cancel()
	data, mime, name, err := a.bridge.Load().FetchMedia(ctx, r.PathValue("event"), r.URL.Query().Get("thumb") == "1", intParam(r, "max", 640))
	if err != nil {
		writeJSON(w, 404, map[string]string{"error": err.Error()})
		return
	}
	w.Header().Set("Content-Type", mime)
	w.Header().Set("Content-Length", strconv.Itoa(len(data)))
	w.Header().Set("Cache-Control", "private, max-age=604800")
	if name != "" && !strings.HasPrefix(mime, "image/") {
		w.Header().Set("Content-Disposition", "inline; filename=\""+strings.ReplaceAll(name, "\"", "")+"\"")
	}
	w.Write(data)
}
