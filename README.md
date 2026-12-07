# wa-bot

[![CI](https://github.com/swadhin-biswas/wa-bot/actions/workflows/ci.yml/badge.svg)](https://github.com/swadhin-biswas/wa-bot/actions/workflows/ci.yml)

A personal WhatsApp archiver that runs as a **linked companion device** and stores
everything in SQLite, with media download and optional Telegram forwarding.
No root, no APK modification: it links to your own account exactly like
WhatsApp Web/Desktop does.

Built with [whatsmeow](https://github.com/tulir/whatsmeow), pure-Go SQLite
(`modernc.org/sqlite`) so the binary is static and runs on Android/Termux
without cgo.

> Only link your own WhatsApp account. Unofficial clients violate WhatsApp's
> terms and can get an account banned; treat this as a personal backup tool.

## Features

- Receives every message for your account while paired, including groups
- Archives text, captions, raw protobuf JSON, and media (image, video, audio,
  document, sticker), view-once included, with SHA-256 deduplication
- Archives status broadcasts as `status:*` messages
- Revokes and edits are recorded as events; **originals are never deleted**
- Read receipts are off by default (`-mark-read` to opt in); presence and typing
  are never sent
- Full-text search (SQLite FTS5)
- Chat export to self-contained HTML or JSON with relative media links
- Optional Telegram forwarding of text and media (50 MB bot limit)

## Files

| File | Purpose |
|---|---|
| `main.go` | pairing, event loop, CLI |
| `archive.go` | SQLite schema and archive operations |
| `media.go` | message classification, media download |
| `telegram.go` | outbox worker for your own Telegram bot |
| `wa-bot-android-arm64` | Termux binary (most phones) |
| `wa-bot-android-armv7` | Termux binary (older 32-bit phones) |
| `wa-bot-linux-amd64` | desktop/server binary |

## Android app

`android/` is a Kotlin Material 3 app that runs the engine as a foreground
service and shows the archive UI in a local WebView (chat list, media viewer,
search, chat export, Telegram settings). The UI server binds to
`127.0.0.1` only and requires a per-install token.

```bash
# rebuild the engine for the phone and package it into the app
CGO_ENABLED=0 GOOS=linux GOARCH=arm64 go build -trimpath -ldflags="-s -w" \
  -o android/app/src/main/jniLibs/arm64-v8a/libcircewa.so .

cd android
./gradlew :app:assembleDebug
adb install -r app/build/outputs/apk/debug/app-debug.apk
```

Pairing is done in the app (phone number → pairing code). Once paired, the
app switches to the chat UI automatically.

## Run on Android (Termux, no root)

1. Install **Termux** from F-Droid (not Play Store) and optionally **Termux:Boot**.
2. Copy the binary into Termux, e.g. from shared storage:

   ```bash
   termux-setup-storage
   cp /sdcard/Download/wa-bot-android-arm64 ~/wa-bot
   chmod +x ~/wa-bot
   ```

   (Or `adb push wa-bot-android-arm64 /data/local/tmp/` and move it.)

3. Keep the phone awake for the service:

   ```bash
   termux-wake-lock
   ```

   And in Android settings disable battery optimisation for Termux.

4. Start and pair:

   ```bash
   ~/wa-bot -data-dir ~/wa-bot-data -phone 919812345678
   ```

   A QR is printed in the terminal; with `-phone` a pairing code is also
   generated. On the phone: **WhatsApp > Settings > Linked devices >
   Link a device** (scan the QR, or "Link with phone number" and enter the code).

5. Archive and search:

   ```bash
   ~/wa-bot -stats    -data-dir ~/wa-bot-data
   ~/wa-bot -search "invoice" -data-dir ~/wa-bot-data
   ~/wa-bot -export-chat 9198...@s.whatsapp.net -export-format html \
            -export-out chat.html -data-dir ~/wa-bot-data
   ```

Everything lands in `~/wa-bot-data/`:

```
wa-bot-data/
├── archive.db     # messages, media index, events, outbox
├── device.db      # linked-device credentials (keep private!)
├── media/yyyy/mm/<sha256>.<ext>
```

## Optional: Telegram forwarding

Create a bot with `@BotFather`, send it a message, get your chat id from
`https://api.telegram.org/bot<TOKEN>/getUpdates`, then:

```bash
export TELEGRAM_BOT_TOKEN="123456:ABC..."
export TELEGRAM_CHAT_ID="123456789"
export TELEGRAM_MODE="both"        # off | media | text | both
export TELEGRAM_MAX_MB="49"        # Bot API limit for documents
export TELEGRAM_INCLUDE_FROM_ME="0" # 1 to forward your own sent messages too
~/wa-bot -data-dir ~/wa-bot-data
```

Files larger than the limit stay in the local archive and are marked
`too_large` in the `outbox` table.

## Autostart after reboot

With Termux:Boot installed:

```bash
mkdir -p ~/.termux/boot
cat > ~/.termux/boot/wa-bot <<'EOF'
#!/data/data/com.termux/files/usr/bin/sh
termux-wake-lock
export TELEGRAM_BOT_TOKEN="..."
export TELEGRAM_CHAT_ID="..."
export TELEGRAM_MODE="media"
nohup $HOME/wa-bot -data-dir $HOME/wa-bot-data >> $HOME/wa-bot.log 2>&1 &
EOF
chmod +x ~/.termux/boot/wa-bot
```

## Run 24/7 on a PC/server instead

The same binary works on Linux/macOS/Windows (build for your platform). The
phone can stay offline for days; the companion keeps receiving messages.

## Build from source

```bash
go build -o wa-bot .                              # native
CGO_ENABLED=0 GOOS=linux GOARCH=arm64 go build -trimpath -ldflags="-s -w" -o wa-bot-android-arm64 .
CGO_ENABLED=0 GOOS=linux GOARCH=arm   go build -trimpath -ldflags="-s -w" -o wa-bot-android-armv7 .
```

Self-test (no phone needed):

```bash
./wa-bot -selftest -data-dir /tmp/wa-bot-test
```

## Authors

- **Swadhin Biswas** &lt;swadhinbiswas.cse@gmail.com&gt; — maintainer · [@swadhinbiswas](https://github.com/swadhinbiswas)
- **CIRCE** &lt;swadhinbiswas.github@gmail.com&gt; — co-author · [@swadhin-biswas](https://github.com/swadhin-biswas)

## Notes

- The linked device receives messages in real time; if the bot is offline,
  WhatsApp queues them and delivers a history sync when it reconnects.
- View-once media is downloaded like any other attachment because
  `whatsmeow` unwraps it (`IsViewOnce`) and the client decides what to keep.
- Keep `device.db` private: it contains the linked-device credentials.
- To unlink: WhatsApp > Linked devices > log out, or delete `device.db`.
