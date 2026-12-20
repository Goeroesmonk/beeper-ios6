# OldBeep — Beeper (and WhatsApp) on iOS 6

OldBeep lets a jailbroken iPhone on iOS 6 read and send your Beeper chats,
including WhatsApp chats bridged through Beeper.

```
iPhone (iOS 6) ──HTTPS──▶ reverse proxy ──▶ OldBeep server ──Matrix + E2EE──▶ Beeper
  OldBeep.app            (Caddy / nginx)      (Pterodactyl)                  (WhatsApp, …)
```

The phone does nothing heavy. The **server** signs in to Beeper, handles
end-to-end encryption, and converts media to formats iOS 6 can show. The
**app** is a small native UIKit client.

| Folder | What it is |
| --- | --- |
| `server/` | Go server (pure Go → one static binary) |
| `pterodactyl/` | Pterodactyl egg that downloads and runs the server |
| `ios/` | Theos project for the iOS 6 app (Objective-C, ARC, armv7/armv7s) |

## Setup in 4 steps

### 1. Install the server (Pterodactyl)

1. **Admin → Nests → Import Egg** and choose `pterodactyl/egg-oldbeep.json`.
   The egg has an update URL, so the Panel can pull new versions of it.
   Installing downloads the prebuilt server from the latest GitHub Release.
2. Create a server with the egg and give it a port. There's only one optional
   setting: **Public URL** (see step 3).
3. Start the server.

### 2. Sign in to Beeper, in the console

```
login you@example.com
123456                      ← the code Beeper emails you
recovery EsTx xxxx xxxx …   ← your Beeper recovery key (Settings → Security)
```

That's it. The server saves its session in `data/session.json` and prints the
pairing QR code. The recovery key is optional but recommended: it verifies
the session and restores keys so older encrypted messages can be read. The key
is used once and isn't stored.

Other console commands: `qr` (show the QR code again), `status`, `logout`
(signs out and wipes local data), `help`.

> Sign-in uses the same email-code flow as Beeper's own Matrix adapter
> ([beeper/chat-adapter-matrix](https://github.com/beeper/chat-adapter-matrix)).
> It isn't a documented public API and could change.

### 3. Put it behind an HTTPS reverse proxy

The server speaks plain HTTP; HTTPS comes from a reverse proxy in front of it.
Point the proxy at the server's port, then set the egg's **Public URL** to the
proxy address (e.g. `https://chat.example.com`) and restart, so the QR code
contains the right address.

iOS 6 only supports **AES-CBC** cipher suites (no AES-GCM or ChaCha20), and
the app's long-polls take up to ~55 s. So keep CBC suites enabled and set a
read timeout of at least 90 s.

**Caddy**: its defaults already include an iOS 6-compatible suite:

```
chat.example.com {
    reverse_proxy 127.0.0.1:25565 {
        transport http {
            read_timeout 90s
        }
    }
}
```

**nginx**

```nginx
server {
    listen 443 ssl;
    server_name chat.example.com;
    ssl_certificate     /etc/letsencrypt/live/chat.example.com/fullchain.pem;
    ssl_certificate_key /etc/letsencrypt/live/chat.example.com/privkey.pem;
    ssl_protocols TLSv1.2 TLSv1.3;
    ssl_ciphers ECDHE-ECDSA-AES128-GCM-SHA256:ECDHE-RSA-AES128-GCM-SHA256:ECDHE-RSA-AES128-SHA256:ECDHE-RSA-AES128-SHA:ECDHE-RSA-AES256-SHA;
    client_max_body_size 25m;

    location / {
        proxy_pass http://127.0.0.1:25565;
        proxy_read_timeout 90s;
        proxy_buffering off;
    }
}
```

Without a proxy, everything works over plain HTTP for testing on your LAN,
but the pairing token then travels unencrypted.

### 4. Pair the iPhone

Open OldBeep, tap **Scan QR code**, and point it at the QR code in the console
(or at `data/pair.png` in the File Manager). Anyone with that QR code can
read your chats, so treat it like a password. To unpair every phone, change
`api_token` in `config.yml` and restart.

## Configuration file

On first start the server creates `config.yml` with comments. You normally
don't need to edit it. It contains:

| Key | Default | |
| --- | --- | --- |
| `public_url` | empty → this server's IP:port over HTTP | overridden by the egg's Public URL |
| `api_token` | random, generated | pairing secret (inside the QR code) |
| `show_qr` | `true` | print the QR code at startup |
| `homeserver` | `https://matrix.beeper.com` | |
| `access_token` / `username` / `password` / `recovery_key` | empty | advanced: sign in without the console wizard |
| `listen` | empty → `SERVER_IP:SERVER_PORT` | |
| `data_dir` | `data` | database, encryption keys, media cache |
| `device_name`, `hide_bridge_bots`, `debug` | | |

The encryption store's key is generated separately in `data/pickle.key`, so
editing `config.yml` can't lock you out of your encryption keys.

### Running it outside Pterodactyl

```sh
cd server
CGO_ENABLED=0 go build -o oldbeep .
./oldbeep          # then type: login you@example.com
```

Voice notes are converted from Opus to AAC if `ffmpeg` is on the PATH.

## Build the iOS 6 app

You need [Theos](https://theos.dev) on the M2 MacBook (or Linux/WSL), plus an
SDK that still contains armv7 stubs, such as **iPhoneOS9.3.sdk**, in
`$THEOS/sdks`.

```sh
cd ios
make package                                # → packages/com.oldbeep.app_*.deb
make install THEOS_DEVICE_IP=<iphone-ip>    # via SSH (OpenSSH from Cydia)
```

### QR scanner (ZBar)

iOS 6 has no built-in QR scanner, so the app uses the **ZBar iPhone SDK**
(LGPL 2.1, not bundled here). Download it and copy it so that you have:

```
ios/vendor/ZBarSDK/libzbar.a
ios/vendor/ZBarSDK/Headers/ZBarSDK/ZBarSDK.h
```

The Makefile detects it automatically. Without ZBar, the app still builds, and
you pair by typing the server and token, or by opening the `oldbeep://pair?…`
link in Safari on the phone.

### Toolchain notes

- Modern Xcode (14+) dropped armv7. If the linker refuses armv7, try adding
  `OldBeep_LDFLAGS += -ld_classic`, or use the Linux Theos toolchain with
  iPhoneOS9.3.sdk.
- The app uses only iOS 5/6 APIs (`NSURLConnection`, `NSJSONSerialization`,
  `UIRefreshControl`, ARC) and frame-based layout.

## Features

- Chat list with unread badges, search, pull to refresh
- Conversations with bubbles, sender names in groups, replies, edits and deletions
- Send text, replies (long-press a message) and photos
- Photos and stickers (WebP → JPEG), zoomable viewer; video and voice notes
- Live updates via long polling; QR-code pairing

## Limitations

- No push notifications. Messages arrive while the app is open.
- Messages from before the server's first sign-in need the recovery key (and
  Beeper's key backup) to decrypt.
- The iOS app hasn't been compiled or run on a device yet. Expect a round of
  fixes the first time it's built.

## Status

- Server: builds, unit tests pass, and it starts up and waits for `login`
  correctly. Sign-in against real Beeper hasn't been tested yet.
- iOS app: written but **not yet compiled**.
