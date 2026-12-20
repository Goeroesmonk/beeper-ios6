# OldBeep — Beeper (and WhatsApp) on iOS 6

OldBeep lets a jailbroken iPhone on iOS 6 read and send your Beeper chats,
including WhatsApp chats bridged through Beeper.

```
iPhone (iOS 6)  ──HTTPS / simple JSON──▶  OldBeep server  ──Matrix + E2EE──▶  Beeper
  OldBeep.app                              (Pterodactyl)                     (WhatsApp, …)
```

The phone does nothing heavy. The **server** logs in to Beeper's Matrix
homeserver, handles end-to-end encryption and modern TLS, and converts media
to formats iOS 6 can show. The **app** is a small native UIKit client that
talks to the server.

| Folder | What it is |
| --- | --- |
| `server/` | Go server (pure Go, no cgo → one static binary) |
| `pterodactyl/` | Pterodactyl egg that builds and runs the server |
| `ios/` | Theos project for the iOS 6 app (Objective-C, ARC, armv7/armv7s) |

## Features

- Chat list with unread badges, search, pull to refresh
- Conversations with bubbles, sender names in groups, replies, edits and deletions
- Send text, replies (long-press a message) and photos (camera or library)
- Photos and stickers (WebP → JPEG on the server), full-screen zoomable viewer
- Video and voice notes (Opus → AAC if `ffmpeg` is on the server's PATH)
- Live updates via long polling
- **QR pairing**: the server prints a QR code, the app scans it

## 1. Run the server on Pterodactyl

1. In the Panel, go to **Admin → Nests → Import Egg** and import
   `pterodactyl/egg-oldbeep.json`.
2. Create a server with that egg. Give it an allocation (port) the phone can reach.
3. Fill in the **Startup** variables:
   - **Matrix access token**: see [Getting a Beeper access token](#getting-a-beeper-access-token).
   - **Recovery key**: your Beeper recovery key. This verifies the new session and
     restores the keys for older encrypted messages. Without it, history before the
     server's first login shows as "Unable to decrypt".
   - **App pairing token**: any long random string, e.g. from `openssl rand -hex 24`.
   - **Public URL** (optional): what the phone should connect to, e.g.
     `https://chat.example.com:25565`. If empty, the allocation IP and port are used.
   - **TLS certificate/key**: upload `fullchain.pem` and `privkey.pem` to `data/` and
     set `data/fullchain.pem` and `data/privkey.pem`. Strongly recommended: without TLS,
     the pairing token travels in plain text.
4. Reinstall the server, so the installer clones this repo and builds the binary.
   Then start it.
5. The console shows a QR code. Type `qr` in the console to show it again. It's
   also saved as `data/pair.png`, which you can open from the File Manager.

The server only accepts the iPhone app's requests if they carry the pairing
token, which is inside the QR code. **Treat the QR code like a password.**

### Running it outside Pterodactyl

```sh
cd server
CGO_ENABLED=0 go build -o oldbeep .
API_TOKEN=... ACCESS_TOKEN=... RECOVERY_KEY="..." ./oldbeep
```

All settings are environment variables, or lines in `data/oldbeep.env`:

| Variable | Default | |
| --- | --- | --- |
| `HOMESERVER` | `https://matrix.beeper.com` | |
| `ACCESS_TOKEN` | | or `MATRIX_USER` + `MATRIX_PASSWORD` |
| `RECOVERY_KEY` | | Beeper recovery key |
| `API_TOKEN` | **required** | pairing secret for the app |
| `SERVER_PORT` / `SERVER_IP` | `8080` / `0.0.0.0` | set by Pterodactyl |
| `PUBLIC_URL` | auto | address put in the QR code |
| `TLS_CERT`, `TLS_KEY` | | PEM paths; enables HTTPS |
| `DATA_DIR` | `./data` | database, crypto keys, media cache |
| `SHOW_QR` | `true` | print the QR code at startup |
| `DEBUG` | `false` | verbose logs |

TLS is configured to also offer the AES-CBC cipher suites that iOS 6 supports.

### Getting a Beeper access token

Beeper's own Matrix adapter, [beeper/chat-adapter-matrix](https://github.com/beeper/chat-adapter-matrix),
supports logging in with a homeserver URL plus an access token, and ships a
helper script (`scripts/get-access-token.ts`) that generates Beeper
credentials interactively. Use that, or any other way you trust, to get a token
for a **new** session, then paste it into `ACCESS_TOKEN`.

Don't reuse the token of an existing Beeper app session: the encryption keys
would clash. If you change tokens later, delete `data/crypto.db` so the
server starts a fresh encrypted session.

## 2. Build the iOS 6 app

You need [Theos](https://theos.dev) on the M2 MacBook (or Linux/WSL), plus an
iOS SDK that still contains armv7 stubs, such as **iPhoneOS9.3.sdk**, in
`$THEOS/sdks`.

```sh
cd ios
make package            # builds packages/com.oldbeep.app_*.deb
make install THEOS_DEVICE_IP=<iphone-ip>   # via SSH (OpenSSH from Cydia)
```

Or copy the `.deb` to the phone and install it with iFile or `dpkg -i`, then
run `uicache`.

### QR scanner (ZBar)

iOS 6 has no built-in QR scanner, so the app uses the **ZBar iPhone SDK**
(LGPL 2.1, not bundled in this repo). Download the ZBar iPhone SDK, then copy
it so that you have:

```
ios/vendor/ZBarSDK/libzbar.a
ios/vendor/ZBarSDK/Headers/ZBarSDK/ZBarSDK.h
```

The Makefile detects it automatically. Without ZBar, the app still builds, and
you pair by typing the server and token, or by opening the `oldbeep://pair?...`
link (the URL in the QR code) in Safari on the phone.

### Toolchain notes

- Modern Xcode (14+) dropped armv7. If the linker refuses armv7, try adding
  `OldBeep_LDFLAGS += -ld_classic`, or use the Linux Theos toolchain with
  iPhoneOS9.3.sdk.
- The app uses only iOS 5/6 APIs (`NSURLConnection`, `NSJSONSerialization`,
  `UIRefreshControl`, ARC) and frame-based layout.

## 3. Pair

1. Open OldBeep on the iPhone. The **Connect** screen appears.
2. Tap **Scan QR code** and point the camera at the server console or `pair.png`.
3. The chat list loads once the server has finished its first sync.

## Limitations

- No push notifications. Messages arrive while the app is open; the badge
  updates when you open it.
- Messages from before the server's first login need `RECOVERY_KEY` (and
  Beeper's key backup) to decrypt.
- Beeper is a third-party service. Bridged networks (WhatsApp etc.) are
  handled by Beeper; this project only talks to Beeper's Matrix server.
- The iOS app hasn't been compiled or run on a device yet. Expect a round of
  fixes the first time it's built.

## Status

- Server: builds, and its unit tests pass (`go test ./...` in `server/`).
- iOS app: written but **not yet compiled**. First build will happen on the M2 MacBook.
