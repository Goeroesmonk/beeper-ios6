package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"sync"
	"sync/atomic"
	"time"
)

// Store is the app-facing cache: a flattened, decrypted view of chats and
// messages that the iOS client reads. Every change bumps a global sequence
// number so the phone can long-poll for "everything after seq N".
type Store struct {
	db  *sql.DB
	seq atomic.Int64

	mu      sync.Mutex
	waiters map[chan struct{}]struct{}
}

type Chat struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	Avatar   string `json:"avatar,omitempty"`
	LastTS   int64  `json:"last_ts"`
	LastText string `json:"last_text"`
	Unread   int    `json:"unread"`
	Hidden   bool   `json:"hidden,omitempty"`
	Seq      int64  `json:"seq"`
}

type Media struct {
	URL      string          `json:"url,omitempty"`
	File     json.RawMessage `json:"file,omitempty"`
	Mime     string          `json:"mime,omitempty"`
	Width    int             `json:"w,omitempty"`
	Height   int             `json:"h,omitempty"`
	Size     int             `json:"size,omitempty"`
	Duration int             `json:"duration,omitempty"`
	Name     string          `json:"name,omitempty"`
}

type Message struct {
	EventID    string `json:"id"`
	RoomID     string `json:"room"`
	Sender     string `json:"sender"`
	SenderName string `json:"sender_name"`
	Mine       bool   `json:"mine"`
	TS         int64  `json:"ts"`
	Kind       string `json:"kind"` // text, emote, notice, image, video, audio, file, sticker, location, undecryptable, deleted
	Body       string `json:"body"`
	ReplyTo    string `json:"reply_to,omitempty"`
	Edited     bool   `json:"edited,omitempty"`
	HasMedia   bool   `json:"has_media,omitempty"`
	Width      int    `json:"w,omitempty"`
	Height     int    `json:"h,omitempty"`
	Seq        int64  `json:"seq"`

	media json.RawMessage
	raw   json.RawMessage
	live  bool
}

const schema = `
CREATE TABLE IF NOT EXISTS rooms (
	id TEXT PRIMARY KEY,
	name TEXT NOT NULL DEFAULT '',
	avatar TEXT NOT NULL DEFAULT '',
	last_ts INTEGER NOT NULL DEFAULT 0,
	last_text TEXT NOT NULL DEFAULT '',
	unread INTEGER NOT NULL DEFAULT 0,
	prev_batch TEXT NOT NULL DEFAULT '',
	history_done INTEGER NOT NULL DEFAULT 0,
	hidden INTEGER NOT NULL DEFAULT 0,
	seq INTEGER NOT NULL DEFAULT 0
);
CREATE TABLE IF NOT EXISTS messages (
	event_id TEXT PRIMARY KEY,
	room_id TEXT NOT NULL,
	sender TEXT NOT NULL,
	sender_name TEXT NOT NULL DEFAULT '',
	mine INTEGER NOT NULL DEFAULT 0,
	ts INTEGER NOT NULL,
	kind TEXT NOT NULL,
	body TEXT NOT NULL DEFAULT '',
	reply_to TEXT NOT NULL DEFAULT '',
	edited INTEGER NOT NULL DEFAULT 0,
	media TEXT NOT NULL DEFAULT '',
	raw TEXT NOT NULL DEFAULT '',
	live INTEGER NOT NULL DEFAULT 1,
	seq INTEGER NOT NULL DEFAULT 0
);
CREATE INDEX IF NOT EXISTS messages_room_ts ON messages(room_id, ts);
CREATE INDEX IF NOT EXISTS messages_seq ON messages(seq);
CREATE INDEX IF NOT EXISTS messages_kind ON messages(kind);
CREATE INDEX IF NOT EXISTS rooms_seq ON rooms(seq);
CREATE TABLE IF NOT EXISTS kv (k TEXT PRIMARY KEY, v TEXT NOT NULL);
`

func OpenStore(path string) (*Store, error) {
	db, err := sql.Open("sqlite", "file:"+path+"?_pragma=journal_mode(WAL)&_pragma=busy_timeout(10000)&_pragma=synchronous(NORMAL)")
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	if _, err = db.Exec(schema); err != nil {
		return nil, err
	}
	s := &Store{db: db, waiters: map[chan struct{}]struct{}{}}
	var a, b sql.NullInt64
	db.QueryRow("SELECT MAX(seq) FROM rooms").Scan(&a)
	db.QueryRow("SELECT MAX(seq) FROM messages").Scan(&b)
	s.seq.Store(max(a.Int64, b.Int64))
	return s, nil
}

func (s *Store) next() int64 { return s.seq.Add(1) }

func (s *Store) CurrentSeq() int64 { return s.seq.Load() }

// notify wakes all long-pollers.
func (s *Store) notify() {
	s.mu.Lock()
	for ch := range s.waiters {
		close(ch)
		delete(s.waiters, ch)
	}
	s.mu.Unlock()
}

// Wait blocks until seq advances past since, ctx ends, or timeout passes.
func (s *Store) Wait(ctx context.Context, since int64, timeout time.Duration) {
	if s.CurrentSeq() > since {
		return
	}
	ch := make(chan struct{})
	s.mu.Lock()
	s.waiters[ch] = struct{}{}
	s.mu.Unlock()
	if s.CurrentSeq() > since {
		s.mu.Lock()
		delete(s.waiters, ch)
		s.mu.Unlock()
		return
	}
	t := time.NewTimer(timeout)
	defer t.Stop()
	select {
	case <-ch:
	case <-t.C:
	case <-ctx.Done():
	}
	s.mu.Lock()
	delete(s.waiters, ch)
	s.mu.Unlock()
}

func (s *Store) KVGet(k string) string {
	var v string
	s.db.QueryRow("SELECT v FROM kv WHERE k=?", k).Scan(&v)
	return v
}

func (s *Store) KVSet(k, v string) {
	s.db.Exec("INSERT INTO kv(k,v) VALUES(?,?) ON CONFLICT(k) DO UPDATE SET v=excluded.v", k, v)
}

func (s *Store) ensureRoom(roomID string) {
	s.db.Exec("INSERT OR IGNORE INTO rooms(id, seq) VALUES(?, ?)", roomID, s.next())
}

func (s *Store) SetRoomName(roomID, name string) {
	s.ensureRoom(roomID)
	s.db.Exec("UPDATE rooms SET name=?, seq=? WHERE id=?", name, s.next(), roomID)
	s.notify()
}

func (s *Store) SetRoomAvatar(roomID, avatar string) {
	s.ensureRoom(roomID)
	s.db.Exec("UPDATE rooms SET avatar=?, seq=? WHERE id=?", avatar, s.next(), roomID)
	s.notify()
}

func (s *Store) SetRoomHidden(roomID string, hidden bool) {
	s.ensureRoom(roomID)
	s.db.Exec("UPDATE rooms SET hidden=?, seq=? WHERE id=?", hidden, s.next(), roomID)
	s.notify()
}

// ClearChats hides every chat and drops its cached messages, e.g. after
// WhatsApp is unlinked. The app removes hidden chats on its next poll.
func (s *Store) ClearChats() {
	s.db.Exec("DELETE FROM messages")
	s.db.Exec("UPDATE rooms SET hidden=1, seq=?", s.next())
	s.notify()
}

func (s *Store) SetUnread(roomID string, n int) {
	s.ensureRoom(roomID)
	res, _ := s.db.Exec("UPDATE rooms SET unread=?, seq=? WHERE id=? AND unread<>?", n, s.next(), roomID, n)
	if res != nil {
		if c, _ := res.RowsAffected(); c > 0 {
			s.notify()
		}
	}
}

// SetPrevBatch records the pagination token for a room the first time we
// see it, so history can be fetched backwards from there.
func (s *Store) SetPrevBatchIfEmpty(roomID, token string) {
	if token == "" {
		return
	}
	s.ensureRoom(roomID)
	s.db.Exec("UPDATE rooms SET prev_batch=? WHERE id=? AND prev_batch='' AND history_done=0", token, roomID)
}

func (s *Store) PrevBatch(roomID string) (token string, done bool) {
	s.db.QueryRow("SELECT prev_batch, history_done FROM rooms WHERE id=?", roomID).Scan(&token, &done)
	return
}

func (s *Store) SetPrevBatch(roomID, token string) {
	done := token == ""
	s.db.Exec("UPDATE rooms SET prev_batch=?, history_done=? WHERE id=?", token, done, roomID)
}

func preview(m *Message) string {
	switch m.Kind {
	case "image":
		return "📷 Photo"
	case "video":
		return "🎥 Video"
	case "audio":
		return "🎤 Audio"
	case "file":
		return "📎 " + m.Body
	case "sticker":
		return "Sticker"
	case "location":
		return "📍 Location"
	case "undecryptable":
		return "🔒 Encrypted message"
	case "deleted":
		return "Message deleted"
	case "emote":
		return "* " + m.SenderName + " " + m.Body
	}
	return m.Body
}

// PutMessage inserts a message. Live messages also update the chat preview.
// Returns true if it was new.
func (s *Store) PutMessage(m *Message) bool {
	s.ensureRoom(m.RoomID)
	seq := s.next()
	res, err := s.db.Exec(`INSERT INTO messages(event_id, room_id, sender, sender_name, mine, ts, kind, body, reply_to, edited, media, raw, live, seq)
		VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?,?)
		ON CONFLICT(event_id) DO UPDATE SET
			sender_name=excluded.sender_name, kind=excluded.kind, body=excluded.body, reply_to=excluded.reply_to,
			media=excluded.media, raw=excluded.raw, seq=excluded.seq
		WHERE messages.kind='undecryptable' AND excluded.kind<>'undecryptable'`,
		m.EventID, m.RoomID, m.Sender, m.SenderName, m.Mine, m.TS, m.Kind, m.Body, m.ReplyTo, m.Edited,
		string(m.media), string(m.raw), m.live, seq)
	if err != nil {
		return false
	}
	if c, _ := res.RowsAffected(); c == 0 {
		return false
	}
	s.db.Exec("UPDATE rooms SET last_ts=?, last_text=?, seq=? WHERE id=? AND last_ts<=?",
		m.TS, preview(m), s.next(), m.RoomID, m.TS)
	s.notify()
	return true
}

func (s *Store) EditMessage(targetID, newBody string) {
	var roomID string
	var ts int64
	if s.db.QueryRow("SELECT room_id, ts FROM messages WHERE event_id=?", targetID).Scan(&roomID, &ts) != nil {
		return
	}
	s.db.Exec("UPDATE messages SET body=?, edited=1, seq=?, live=1 WHERE event_id=?", newBody, s.next(), targetID)
	s.db.Exec("UPDATE rooms SET last_text=?, seq=? WHERE id=? AND last_ts=?", newBody, s.next(), roomID, ts)
	s.notify()
}

func (s *Store) DeleteMessage(targetID string) {
	s.db.Exec("UPDATE messages SET kind='deleted', body='', media='', seq=?, live=1 WHERE event_id=?", s.next(), targetID)
	s.notify()
}

func (s *Store) MediaFor(eventID string) (*Media, bool) {
	var raw string
	if s.db.QueryRow("SELECT media FROM messages WHERE event_id=?", eventID).Scan(&raw) != nil || raw == "" {
		return nil, false
	}
	var m Media
	if json.Unmarshal([]byte(raw), &m) != nil {
		return nil, false
	}
	return &m, true
}

func (s *Store) Undecryptable(roomID string, limit int) []*Message {
	q := "SELECT event_id, room_id, raw, live FROM messages WHERE kind='undecryptable' AND raw<>''"
	args := []any{}
	if roomID != "" {
		q += " AND room_id=?"
		args = append(args, roomID)
	}
	q += " ORDER BY ts DESC LIMIT ?"
	args = append(args, limit)
	rows, err := s.db.Query(q, args...)
	if err != nil {
		return nil
	}
	defer rows.Close()
	var out []*Message
	for rows.Next() {
		var m Message
		var raw string
		rows.Scan(&m.EventID, &m.RoomID, &raw, &m.live)
		m.raw = json.RawMessage(raw)
		out = append(out, &m)
	}
	return out
}

const chatCols = "id, name, avatar, last_ts, last_text, unread, hidden, seq"

func scanChats(rows *sql.Rows) []*Chat {
	defer rows.Close()
	out := []*Chat{}
	for rows.Next() {
		var c Chat
		rows.Scan(&c.ID, &c.Name, &c.Avatar, &c.LastTS, &c.LastText, &c.Unread, &c.Hidden, &c.Seq)
		out = append(out, &c)
	}
	return out
}

func (s *Store) Chats(limit int) []*Chat {
	rows, err := s.db.Query("SELECT "+chatCols+" FROM rooms WHERE hidden=0 AND last_ts>0 ORDER BY last_ts DESC LIMIT ?", limit)
	if err != nil {
		return []*Chat{}
	}
	return scanChats(rows)
}

func (s *Store) ChatsSince(seq int64) []*Chat {
	rows, err := s.db.Query("SELECT "+chatCols+" FROM rooms WHERE seq>? AND last_ts>0 ORDER BY last_ts DESC LIMIT 200", seq)
	if err != nil {
		return []*Chat{}
	}
	return scanChats(rows)
}

func (s *Store) Chat(roomID string) *Chat {
	rows, err := s.db.Query("SELECT "+chatCols+" FROM rooms WHERE id=?", roomID)
	if err != nil {
		return nil
	}
	cs := scanChats(rows)
	if len(cs) == 0 {
		return nil
	}
	return cs[0]
}

const msgCols = "event_id, room_id, sender, sender_name, mine, ts, kind, body, reply_to, edited, media, seq"

func scanMessages(rows *sql.Rows) []*Message {
	defer rows.Close()
	out := []*Message{}
	for rows.Next() {
		var m Message
		var media string
		rows.Scan(&m.EventID, &m.RoomID, &m.Sender, &m.SenderName, &m.Mine, &m.TS, &m.Kind, &m.Body, &m.ReplyTo, &m.Edited, &media, &m.Seq)
		if media != "" {
			m.HasMedia = true
			var md Media
			if json.Unmarshal([]byte(media), &md) == nil {
				m.Width, m.Height = md.Width, md.Height
			}
		}
		out = append(out, &m)
	}
	return out
}

// Messages returns up to limit messages older than beforeTS (0 = newest),
// in ascending time order.
func (s *Store) Messages(roomID string, beforeTS int64, limit int) []*Message {
	if beforeTS <= 0 {
		beforeTS = 1 << 62
	}
	rows, err := s.db.Query("SELECT "+msgCols+" FROM messages WHERE room_id=? AND ts<? ORDER BY ts DESC LIMIT ?", roomID, beforeTS, limit)
	if err != nil {
		return []*Message{}
	}
	msgs := scanMessages(rows)
	for i, j := 0, len(msgs)-1; i < j; i, j = i+1, j-1 {
		msgs[i], msgs[j] = msgs[j], msgs[i]
	}
	return msgs
}

func (s *Store) CountBefore(roomID string, beforeTS int64) int {
	if beforeTS <= 0 {
		beforeTS = 1 << 62
	}
	var n int
	s.db.QueryRow("SELECT COUNT(*) FROM messages WHERE room_id=? AND ts<?", roomID, beforeTS).Scan(&n)
	return n
}

func (s *Store) LatestEventID(roomID string) string {
	var id string
	s.db.QueryRow("SELECT event_id FROM messages WHERE room_id=? ORDER BY ts DESC LIMIT 1", roomID).Scan(&id)
	return id
}

func (s *Store) MessagesSince(seq int64) []*Message {
	rows, err := s.db.Query("SELECT "+msgCols+" FROM messages WHERE seq>? AND live=1 ORDER BY ts ASC LIMIT 300", seq)
	if err != nil {
		return []*Message{}
	}
	return scanMessages(rows)
}

func (s *Store) RoomsNeedingName() []string {
	rows, err := s.db.Query("SELECT id FROM rooms WHERE name='' AND hidden=0")
	if err != nil {
		return nil
	}
	defer rows.Close()
	var ids []string
	for rows.Next() {
		var id string
		rows.Scan(&id)
		ids = append(ids, id)
	}
	return ids
}
