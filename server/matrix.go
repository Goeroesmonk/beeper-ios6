package main

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"sort"
	"strings"
	"sync/atomic"
	"time"

	"github.com/rs/zerolog"
	"go.mau.fi/util/dbutil"
	_ "modernc.org/sqlite"

	"maunium.net/go/mautrix"
	"maunium.net/go/mautrix/crypto/backup"
	"maunium.net/go/mautrix/crypto/cryptohelper"
	"maunium.net/go/mautrix/event"
	"maunium.net/go/mautrix/id"
)

type Bridge struct {
	cfg    *Config
	log    zerolog.Logger
	cli    *mautrix.Client
	crypto *cryptohelper.CryptoHelper
	store  *Store

	synced         atomic.Bool
	verified       atomic.Bool
	backupRestored atomic.Bool
	lastSyncError  atomic.Value
	recoveryKey    string
}

func NewBridge(cfg *Config, sess *Session, store *Store, log zerolog.Logger) (*Bridge, error) {
	hs, token := cfg.Homeserver, ""
	if sess != nil {
		hs, token = sess.Homeserver, sess.AccessToken
	}
	cli, err := mautrix.NewClient(hs, "", token)
	if err != nil {
		return nil, err
	}
	cli.Log = log.With().Str("component", "matrix").Logger()
	b := &Bridge{cfg: cfg, log: log, cli: cli, store: store, recoveryKey: cfg.RecoveryKey}
	b.lastSyncError.Store("")
	return b, nil
}

func (b *Bridge) Start(ctx context.Context) error {
	cfg := b.cfg
	if b.cli.AccessToken != "" {
		who, err := b.cli.Whoami(ctx)
		if err != nil {
			return fmt.Errorf("Beeper rejected the saved login (type 'logout' then 'login' again): %w", err)
		}
		b.cli.UserID = who.UserID
		b.cli.DeviceID = who.DeviceID
		if who.DeviceID == "" {
			return fmt.Errorf("homeserver did not report a device ID for this access token")
		}
	}

	syncer := b.cli.Syncer.(*mautrix.DefaultSyncer)
	syncer.FilterJSON = &mautrix.Filter{
		Room: &mautrix.RoomFilter{
			Timeline: &mautrix.FilterPart{Limit: cfg.TimelineLimit},
		},
	}

	// The crypto store is SQLite via the pure-Go modernc driver so the
	// binary needs no cgo (important for a plain Pterodactyl container).
	rawDB, err := sql.Open("sqlite", "file:"+filepath.Join(cfg.DataDir, "crypto.db")+
		"?_pragma=foreign_keys(1)&_pragma=journal_mode(WAL)&_pragma=busy_timeout(10000)&_txlock=immediate")
	if err != nil {
		return err
	}
	rawDB.SetMaxOpenConns(1)
	db, err := dbutil.NewWithDB(rawDB, "sqlite3-fk-wal")
	if err != nil {
		return err
	}
	helper, err := cryptohelper.NewCryptoHelper(b.cli, []byte(cfg.PickleKey), db)
	if err != nil {
		return err
	}
	if b.cli.AccessToken == "" {
		helper.LoginAs = &mautrix.ReqLogin{
			Type:                     mautrix.AuthTypePassword,
			Identifier:               mautrix.UserIdentifier{Type: mautrix.IdentifierTypeUser, User: cfg.Username},
			Password:                 cfg.Password,
			InitialDeviceDisplayName: cfg.DeviceName,
		}
	}
	helper.DecryptErrorCallback = b.onDecryptError
	if err = helper.Init(ctx); err != nil {
		return fmt.Errorf("crypto init failed: %w", err)
	}
	b.cli.Crypto = helper
	b.crypto = helper
	b.log.Info().Stringer("user", b.cli.UserID).Stringer("device", b.cli.DeviceID).Msg("Logged in to Matrix")

	syncer.OnSync(b.onSync)
	syncer.OnEventType(event.EventMessage, b.onMessage)
	syncer.OnEventType(event.EventSticker, b.onMessage)
	syncer.OnEventType(event.EventRedaction, b.onRedaction)
	syncer.OnEventType(event.StateRoomName, b.onRoomName)
	syncer.OnEventType(event.StateRoomAvatar, b.onRoomAvatar)
	syncer.OnEventType(event.StateCreate, b.onCreate)

	if b.recoveryKey != "" {
		go b.setupRecovery(ctx, b.recoveryKey)
	}
	go b.syncLoop(ctx)
	return nil
}

func (b *Bridge) syncLoop(ctx context.Context) {
	go func() {
		t := time.NewTicker(time.Minute)
		defer t.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-t.C:
				if b.synced.Load() {
					b.fillMissingNames(ctx)
				}
			}
		}
	}()
	for ctx.Err() == nil {
		err := b.cli.SyncWithContext(ctx)
		if ctx.Err() != nil {
			return
		}
		if err != nil {
			b.lastSyncError.Store(err.Error())
			b.log.Error().Err(err).Msg("Sync failed, retrying in 10s")
			if errors.Is(err, mautrix.MUnknownToken) {
				b.log.Error().Msg("The access token is no longer valid. Get a new one and restart.")
				time.Sleep(60 * time.Second)
			}
			time.Sleep(10 * time.Second)
		}
	}
}

// setupRecovery uses the Beeper/Element recovery key to (1) cross-sign this
// device so other clients trust it and (2) restore old message keys from the
// server-side key backup so history decrypts.
func (b *Bridge) setupRecovery(ctx context.Context, key string) {
	key = strings.TrimSpace(key)
	if key == "" {
		if !b.verified.Load() && b.store.KVGet("verified") == "" {
			b.log.Warn().Msg("No recovery key yet: type 'recovery <your Beeper recovery key>' in the console so older messages decrypt")
		} else {
			b.verified.Store(true)
		}
		return
	}
	sum := sha256.Sum256([]byte(key + "|" + b.cli.DeviceID.String()))
	marker := hex.EncodeToString(sum[:8])
	mach := b.crypto.Machine()

	if b.store.KVGet("backup") == marker {
		b.verified.Store(true)
		b.backupRestored.Store(true)
		return
	}
	if b.store.KVGet("verified") == marker {
		b.verified.Store(true)
	} else if err := mach.VerifyWithRecoveryKey(ctx, key); err != nil {
		b.log.Error().Err(err).Msg("Verifying this device with the recovery key failed")
	} else {
		b.store.KVSet("verified", marker)
		b.verified.Store(true)
		b.log.Info().Msg("Device cross-signed with recovery key")
	}

	keyID, keyData, err := mach.SSSS.GetDefaultKeyData(ctx)
	if err != nil {
		b.log.Error().Err(err).Msg("Couldn't read secret storage key info")
		return
	}
	ssssKey, err := keyData.VerifyRecoveryKey(keyID, key)
	if err != nil && ssssKey == nil {
		b.log.Error().Err(err).Msg("Recovery key doesn't match secret storage")
		return
	}
	secret, err := mach.SSSS.GetDecryptedAccountData(ctx, event.AccountDataMegolmBackupKey, ssssKey)
	if err != nil {
		b.log.Warn().Err(err).Msg("No key backup secret found; skipping history key restore")
		return
	}
	raw := secret
	if decoded, derr := base64.RawStdEncoding.DecodeString(strings.TrimRight(string(secret), "=")); derr == nil && len(decoded) == 32 {
		raw = decoded
	}
	backupKey, err := backup.MegolmBackupKeyFromBytes(raw)
	if err != nil {
		b.log.Error().Err(err).Msg("Invalid key backup secret")
		return
	}
	b.log.Info().Msg("Restoring message keys from server backup (this can take a few minutes)...")
	version, err := mach.DownloadAndStoreLatestKeyBackup(ctx, backupKey)
	if err != nil {
		b.log.Error().Err(err).Msg("Key backup restore failed")
		return
	}
	b.backupRestored.Store(true)
	b.store.KVSet("backup", marker)
	b.log.Info().Str("version", string(version)).Msg("Key backup restored — older messages will now decrypt")
	b.retryUndecryptable(ctx, "", 2000)
}

func (b *Bridge) onDecryptError(evt *event.Event, err error) {
	b.log.Debug().Err(err).Stringer("event", evt.ID).Msg("Decryption failed")
	rawJSON, _ := json.Marshal(evt)
	b.store.PutMessage(&Message{
		EventID:    evt.ID.String(),
		RoomID:     evt.RoomID.String(),
		Sender:     evt.Sender.String(),
		SenderName: b.displayName(evt.RoomID, evt.Sender),
		Mine:       evt.Sender == b.cli.UserID,
		TS:         evt.Timestamp,
		Kind:       "undecryptable",
		Body:       "Waiting for this message (encrypted)",
		raw:        rawJSON,
		live:       true,
	})
}

// retryUndecryptable re-attempts decryption of stored encrypted events,
// e.g. after a key backup restore or when keys arrive late.
func (b *Bridge) retryUndecryptable(ctx context.Context, roomID string, limit int) {
	for _, m := range b.store.Undecryptable(roomID, limit) {
		var evt event.Event
		if json.Unmarshal(m.raw, &evt) != nil {
			continue
		}
		if err := evt.Content.ParseRaw(evt.Type); err != nil {
			continue
		}
		dec, err := b.crypto.Decrypt(ctx, &evt)
		if err != nil {
			continue
		}
		if msg := b.convert(dec); msg != nil {
			msg.live = m.live
			b.store.PutMessage(msg)
		}
	}
}

func (b *Bridge) onSync(ctx context.Context, resp *mautrix.RespSync, since string) bool {
	for roomID, room := range resp.Rooms.Join {
		b.store.ensureRoom(roomID.String())
		b.store.SetUnread(roomID.String(), unreadCount(room))
		if since == "" || room.Timeline.Limited {
			b.store.SetPrevBatchIfEmpty(roomID.String(), room.Timeline.PrevBatch)
		}
	}
	// Accept invites: on the private homeserver these only come from the
	// WhatsApp bridge (new chats, groups).
	for roomID := range resp.Rooms.Invite {
		go func(r id.RoomID) {
			if _, err := b.cli.JoinRoomByID(context.Background(), r); err != nil {
				b.log.Warn().Err(err).Stringer("room", r).Msg("Couldn't accept invite")
			}
		}(roomID)
	}
	for roomID := range resp.Rooms.Leave {
		b.store.SetRoomHidden(roomID.String(), true)
	}
	if !b.synced.Load() {
		// First sync finished processing after this callback returns.
		go func() {
			time.Sleep(2 * time.Second)
			b.synced.Store(true)
			b.fillMissingNames(context.Background())
			b.log.Info().Msg("Initial sync complete")
		}()
	}
	return true
}

// LeaveAllChats leaves and forgets every room the account is in, so chats of
// an unlinked WhatsApp account don't come back, and clears the app's cache.
func (b *Bridge) LeaveAllChats(ctx context.Context) (int, error) {
	resp, err := b.cli.JoinedRooms(ctx)
	if err != nil {
		b.store.ClearChats()
		return 0, err
	}
	n := 0
	for _, roomID := range resp.JoinedRooms {
		if _, err := b.cli.LeaveRoom(ctx, roomID); err != nil {
			b.log.Debug().Err(err).Stringer("room", roomID).Msg("Couldn't leave room")
			continue
		}
		_, _ = b.cli.ForgetRoom(ctx, roomID)
		n++
	}
	b.store.ClearChats()
	return n, nil
}

func (b *Bridge) onRoomName(ctx context.Context, evt *event.Event) {
	if c := evt.Content.AsRoomName(); c != nil {
		b.store.SetRoomName(evt.RoomID.String(), c.Name)
	}
}

func (b *Bridge) onRoomAvatar(ctx context.Context, evt *event.Event) {
	if c := evt.Content.AsRoomAvatar(); c != nil {
		b.store.SetRoomAvatar(evt.RoomID.String(), string(c.URL))
	}
}

func (b *Bridge) onCreate(ctx context.Context, evt *event.Event) {
	if c := evt.Content.AsCreate(); c != nil && c.Type == event.RoomTypeSpace {
		b.store.SetRoomHidden(evt.RoomID.String(), true)
	}
}

func (b *Bridge) onRedaction(ctx context.Context, evt *event.Event) {
	target := evt.Redacts
	if c := evt.Content.AsRedaction(); c != nil && c.Redacts != "" {
		target = c.Redacts
	}
	if target != "" {
		b.store.DeleteMessage(target.String())
	}
}

func (b *Bridge) onMessage(ctx context.Context, evt *event.Event) {
	content := evt.Content.AsMessage()
	if content != nil && content.RelatesTo != nil && content.RelatesTo.GetReplaceID() != "" {
		body := content.Body
		if content.NewContent != nil {
			body = content.NewContent.Body
		}
		b.store.EditMessage(content.RelatesTo.GetReplaceID().String(), body)
		return
	}
	if msg := b.convert(evt); msg != nil {
		msg.live = true
		b.store.PutMessage(msg)
	}
}

func (b *Bridge) displayName(roomID id.RoomID, userID id.UserID) string {
	if b.cli.StateStore != nil {
		if member, err := b.cli.StateStore.GetMember(context.Background(), roomID, userID); err == nil && member != nil && member.Displayname != "" {
			return member.Displayname
		}
	}
	local, _, _ := userID.Parse()
	if local == "" {
		return userID.String()
	}
	return local
}

// convert flattens a decrypted Matrix event into the simple app model.
func (b *Bridge) convert(evt *event.Event) *Message {
	if evt.Type != event.EventMessage && evt.Type != event.EventSticker {
		return nil
	}
	if evt.Content.Parsed == nil {
		_ = evt.Content.ParseRaw(evt.Type)
	}
	c := evt.Content.AsMessage()
	if c == nil {
		return nil
	}
	if c.RelatesTo != nil && c.RelatesTo.GetReplaceID() != "" {
		return nil
	}
	m := &Message{
		EventID:    evt.ID.String(),
		RoomID:     evt.RoomID.String(),
		Sender:     evt.Sender.String(),
		SenderName: b.displayName(evt.RoomID, evt.Sender),
		Mine:       evt.Sender == b.cli.UserID,
		TS:         evt.Timestamp,
		Body:       stripReplyFallback(c.Body),
	}
	if c.RelatesTo != nil && c.RelatesTo.GetReplyTo() != "" {
		m.ReplyTo = c.RelatesTo.GetReplyTo().String()
	}
	if evt.Type == event.EventSticker {
		m.Kind = "sticker"
	} else {
		switch c.MsgType {
		case event.MsgEmote:
			m.Kind = "emote"
		case event.MsgNotice:
			m.Kind = "notice"
		case event.MsgImage:
			m.Kind = "image"
		case event.MsgVideo:
			m.Kind = "video"
		case event.MsgAudio:
			m.Kind = "audio"
		case event.MsgFile:
			m.Kind = "file"
		case event.MsgLocation:
			m.Kind = "location"
			if c.GeoURI != "" {
				m.Body = c.Body + "\n" + c.GeoURI
			}
		default:
			m.Kind = "text"
		}
	}
	if m.Kind == "image" || m.Kind == "video" || m.Kind == "audio" || m.Kind == "file" || m.Kind == "sticker" {
		md := Media{URL: string(c.URL), Name: c.Body}
		if c.FileName != "" {
			md.Name = c.FileName
		}
		if c.File != nil {
			fj, _ := json.Marshal(c.File)
			md.File = fj
			md.URL = string(c.File.URL)
		}
		if c.Info != nil {
			md.Mime, md.Width, md.Height, md.Size, md.Duration = c.Info.MimeType, c.Info.Width, c.Info.Height, c.Info.Size, c.Info.Duration
		}
		if md.URL != "" {
			m.media, _ = json.Marshal(md)
		}
		if m.Kind != "file" && (c.FileName == "" || c.FileName == c.Body) {
			// Body is just the filename; captions arrive when FileName differs.
			m.Body = ""
		}
	}
	return m
}

func stripReplyFallback(body string) string {
	if !strings.HasPrefix(body, "> ") {
		return body
	}
	lines := strings.Split(body, "\n")
	i := 0
	for i < len(lines) && strings.HasPrefix(lines[i], ">") {
		i++
	}
	if i < len(lines) && lines[i] == "" {
		i++
	}
	return strings.Join(lines[i:], "\n")
}

// fillMissingNames gives unnamed rooms (mostly DMs) a name from members.
func (b *Bridge) fillMissingNames(ctx context.Context) {
	ss, ok := b.cli.StateStore.(interface {
		GetRoomJoinedOrInvitedMembers(ctx context.Context, roomID id.RoomID) ([]id.UserID, error)
	})
	if !ok {
		return
	}
	for _, rid := range b.store.RoomsNeedingName() {
		roomID := id.RoomID(rid)
		members, err := ss.GetRoomJoinedOrInvitedMembers(ctx, roomID)
		if err != nil {
			continue
		}
		var names []string
		onlyBots := true
		for _, u := range members {
			if u == b.cli.UserID || (b.cfg.HideBridgeBots && isBridgeBot(u)) {
				continue
			}
			onlyBots = false
			names = append(names, b.displayName(roomID, u))
		}
		if onlyBots && len(members) > 1 && b.cfg.HideBridgeBots {
			// The bridge's management room: not a real chat.
			b.store.SetRoomHidden(rid, true)
			continue
		}
		sort.Strings(names)
		if len(names) > 4 {
			names = append(names[:4], fmt.Sprintf("+%d", len(names)-4))
		}
		if len(names) > 0 {
			b.store.SetRoomName(rid, strings.Join(names, ", "))
		}
	}
}

func isBridgeBot(u id.UserID) bool {
	local, _, _ := u.Parse()
	return strings.HasSuffix(local, "bot") || local == "oldbeep_service"
}

// Backfill fetches older history for a room from the homeserver.
func (b *Bridge) Backfill(ctx context.Context, roomID string, want int) error {
	token, done := b.store.PrevBatch(roomID)
	if done || token == "" {
		return nil
	}
	got := 0
	for pages := 0; got < want && token != "" && pages < 5; pages++ {
		resp, err := b.cli.Messages(ctx, id.RoomID(roomID), token, "", mautrix.DirectionBackward, nil, 50)
		if err != nil {
			return err
		}
		for _, evt := range resp.Chunk {
			evt.RoomID = id.RoomID(roomID)
			if evt.Type == event.EventEncrypted {
				if err := evt.Content.ParseRaw(evt.Type); err != nil {
					continue
				}
				dec, err := b.crypto.Decrypt(ctx, evt)
				if err != nil {
					rawJSON, _ := json.Marshal(evt)
					b.store.PutMessage(&Message{
						EventID: evt.ID.String(), RoomID: roomID, Sender: evt.Sender.String(),
						SenderName: b.displayName(evt.RoomID, evt.Sender), Mine: evt.Sender == b.cli.UserID,
						TS: evt.Timestamp, Kind: "undecryptable", Body: "Unable to decrypt (old message)", raw: rawJSON,
					})
					got++
					continue
				}
				evt = dec
			} else {
				_ = evt.Content.ParseRaw(evt.Type)
			}
			if evt.Type == event.EventMessage {
				if c := evt.Content.AsMessage(); c != nil && c.RelatesTo != nil && c.RelatesTo.GetReplaceID() != "" {
					continue
				}
			}
			if msg := b.convert(evt); msg != nil {
				msg.live = false
				if b.store.PutMessage(msg) {
					got++
				}
			}
		}
		token = resp.End
		b.store.SetPrevBatch(roomID, token)
		if len(resp.Chunk) == 0 {
			b.store.SetPrevBatch(roomID, "")
			break
		}
	}
	return nil
}

func (b *Bridge) SendText(ctx context.Context, roomID, text, replyTo string) (string, error) {
	content := &event.MessageEventContent{MsgType: event.MsgText, Body: text}
	if replyTo != "" {
		content.RelatesTo = (&event.RelatesTo{}).SetReplyTo(id.EventID(replyTo))
	}
	resp, err := b.cli.SendMessageEvent(ctx, id.RoomID(roomID), event.EventMessage, content)
	if err != nil {
		return "", err
	}
	return resp.EventID.String(), nil
}

func (b *Bridge) MarkRead(ctx context.Context, roomID string) error {
	evtID := b.store.LatestEventID(roomID)
	b.store.SetUnread(roomID, 0)
	if evtID == "" {
		return nil
	}
	return b.cli.MarkRead(ctx, id.RoomID(roomID), id.EventID(evtID))
}

func unreadCount(room *mautrix.SyncJoinedRoom) int {
	if room.UnreadNotifications == nil {
		return 0
	}
	return room.UnreadNotifications.NotificationCount
}
