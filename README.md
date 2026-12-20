# OldBeep — WhatsApp on iOS 6

OldBeep lets a jailbroken iPhone on iOS 6 read and send your WhatsApp chats.
It's fully self-hosted: no Beeper account and no third-party service, just
your own server.

```
iPhone (iOS 6) ──HTTPS──▶ reverse proxy ──▶ OldBeep ──▶ Tuwunel (private Matrix server)
  OldBeep.app            (Caddy / nginx)      │                 ▲
                                              └──▶ mautrix-whatsapp ──▶ WhatsApp
```

One Pterodactyl server runs everything. OldBeep starts and watches the
programs below and writes all their configuration itself:

- **[Tuwunel](https://github.com/matrix-construct/tuwunel)**: a lightweight
  Matrix homeserver, private and with federation off.
- **[mautrix-whatsapp](https://github.com/mautrix/whatsapp)**: links to your
  WhatsApp as a "linked device", like WhatsApp Web.
- **OldBeep**: turns your chats into a tiny API the iOS 6 app can use, and
  converts media (WebP → JPEG, Opus → AAC).

| Folder | What it is |
| --- | --- |
| `server/` | OldBeep server (Go, one static binary) |
| `pterodactyl/` | Pterodactyl egg that downloads and runs everything |
| `ios/` | Theos project for the iOS 6 app (Objective-C, ARC, armv7/armv7s) |

## Setup

### 1. Install (Pterodactyl)

1. **Admin → Nests → Import Egg** and choose `pterodactyl/egg-oldbeep.json`.
   The egg has an update URL, so the Panel can pull newer versions.
2. Create a server with the egg: **at least 1 GB RAM** and 2 GB disk, plus
   one port.
3. The installer downloads OldBeep, Tuwunel and mautrix-whatsapp. To update
   them later, click **Reinstall**; your config and data are kept.

### 2. Link WhatsApp

Start the server. On first start the console shows a QR code. On your phone,
open **WhatsApp → Settings → Linked devices → Link a device** and scan it.
The code refreshes about every 20 seconds.

Can't scan? Type `whatsapp +<country code><number>`, e.g. `whatsapp +15551234567`,
and the console shows an 8-character code. In WhatsApp, tap **Link with
phone number instead** and enter it.

Once linked, your chats sync in and the console shows the **iPhone pairing
QR code**.

Console commands: `whatsapp` (link with QR), `whatsapp <number>` (link with
a code), `qr` (iPhone pairing QR plus server and token), `status`, `unlink`,
`help`.

### 3. HTTPS reverse proxy

OldBeep speaks plain HTTP; HTTPS comes from a reverse proxy in front of it.
Point the proxy at the server's port (`8080` in the examples below; use
the port of your Pterodactyl allocation), set the egg's **Public URL** to the
proxy address (e.g. `https://chat.example.com`), and restart so the pairing
QR code contains it.

iOS 6 only supports **AES-CBC** cipher suites (no AES-GCM or ChaCha20), and
the app's update requests stay open for up to ~55 s. So keep CBC suites
enabled and set a read timeout of at least 90 s.

**Caddy** (its defaults include an iOS 6-compatible suite):

```
chat.example.com {
    reverse_proxy 127.0.0.1:8080 {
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
        proxy_pass http://127.0.0.1:8080;
        proxy_read_timeout 90s;
        proxy_buffering off;
    }
}
```

Without a proxy, everything works over plain HTTP for testing on your LAN,
but the pairing token then travels unencrypted.

### 4. Pair the iPhone

Open OldBeep, tap **Scan QR code**, and point it at the pairing code in the
console (or `data/pair.png` in the File Manager). The console also prints
the server address and token under the QR code, for typing them in instead. Anyone with that code can
read your chats, so treat it like a password. To unpair every phone, change
`api_token` in `config.yml` and restart.

## Files on the server

| Path | |
| --- | --- |
| `config.yml` | OldBeep settings, created on first start (rarely needs edits) |
| `data/stack/` | Tuwunel database and bridge config (generated, don't edit) |
| `data/stack/whatsapp/whatsapp.db` | the WhatsApp link: delete it to start over |
| `data/oldbeep.db` | chat cache for the app |

`config.yml` keys: `public_url`, `api_token`, `show_qr`, and advanced ones:
`tuwunel_path`, `bridge_path`, `listen`, `data_dir`, `device_name`, `debug`.
To use an existing Matrix account and bridge instead of the built-in ones,
set `homeserver` and `access_token`.

## Build the iOS 6 app

You need [Theos](https://theos.dev) on a Mac or Linux (WSL works too), plus an
SDK that still contains armv7 stubs, such as **iPhoneOS10.3.sdk**, in
`$THEOS/sdks`.

```sh
cd ios
make package                                # → packages/com.oldbeep.app_*.deb
make install THEOS_DEVICE_IP=<iphone-ip>    # via SSH (OpenSSH from Cydia)
```

### QR scanner (ZBar)

iOS 6 has no built-in QR scanner, so the app uses the **ZBar iPhone SDK**
(LGPL 2.1, not bundled here). Download
[ZBarSDK-1.2.dmg](https://sourceforge.net/projects/zbar/files/iPhoneSDK/ZBarSDK-1.2.dmg/download)
from SourceForge, open it (on Linux or Windows, 7-Zip can extract it), and
copy its inner `ZBarSDK` folder so that you have:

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
  iPhoneOS10.3.sdk.
- The app uses only iOS 5/6 APIs (`NSURLConnection`, `NSJSONSerialization`,
  `UIRefreshControl`, ARC) and frame-based layout.

## Features

- Chat list with unread badges, search, pull to refresh
- Conversations with bubbles, sender names in groups, replies, edits and deletions
- Send text, replies (long-press a message) and photos
- Photos and stickers, zoomable viewer; video and voice notes
- Messages you send from your real phone show up as yours
- Live updates via long polling; QR-code pairing

## Limitations

- No push notifications. Messages arrive while the app is open.
- WhatsApp unlinks a linked device after about 14 days without your phone
  coming online, the same as WhatsApp Web.
- History: the bridge imports the last ~50 messages per chat when you link.
- The iOS app hasn't been compiled or run on a device yet. Expect a round of
  fixes the first time it's built.

## Status

- Server: builds, unit tests pass, and the bridge config edits were checked
  against the bridge framework's real example config. The full stack
  (Tuwunel + bridge + WhatsApp linking) hasn't been run end-to-end yet.
- iOS app: written but **not yet compiled**.
