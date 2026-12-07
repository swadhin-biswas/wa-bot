package main

import (
	"context"
	"crypto/x509"
	"database/sql"
	_ "embed"
	"flag"
	"fmt"
	"net"
	"os"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"

	qrterminal "github.com/mdp/qrterminal/v3"
	"google.golang.org/protobuf/encoding/protojson"
	sqlite3 "modernc.org/sqlite"
	"rsc.io/qr"

	"go.mau.fi/whatsmeow"
	"go.mau.fi/whatsmeow/proto/waE2E"
	"go.mau.fi/whatsmeow/store/sqlstore"
	"go.mau.fi/whatsmeow/types"
	"go.mau.fi/whatsmeow/types/events"
	waLog "go.mau.fi/whatsmeow/util/log"
)

func init() {
	// whatsmeow's sqlstore expects a driver named "sqlite3"; modernc is pure Go,
	// which keeps cross-compilation to Android free of cgo.
	sql.Register("sqlite3", &sqlite3.Driver{})
}

type config struct {
	dataDir, archiveDB, mediaDir, deviceDB    string
	phone, logLevel                           string
	telegramToken, telegramChat, telegramMode string
	telegramMaxMB, mediaMaxMB                 int64
	telegramIncludeFromMe                     bool
	selftest                                  bool
	search                                    string
	stats                                     bool
	markRead                                  bool
	exportChat, exportFormat, exportOut       string
	dns                                       string
	serveAddr, serveToken                     string
}

//go:embed certs.pem
var caBundle []byte

func main() {
	cfg := parseFlags()
	setupDNS(cfg.dns)
	setupTLS()
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer cancel()

	archive, err := OpenArchive(cfg.archiveDB, cfg.mediaDir)
	if err != nil {
		fatal("open archive:", err)
	}
	defer archive.Close()

	if cfg.selftest {
		runSelftest(ctx, archive, cfg)
		return
	}
	if cfg.stats {
		messages, media, pending, _ := archive.Stats()
		fmt.Printf("messages=%d media=%d pending=%d\n", messages, media, pending)
		return
	}
	if cfg.search != "" {
		hits, err := archive.Search(cfg.search, 50)
		if err != nil {
			fatal("search:", err)
		}
		for _, m := range hits {
			fmt.Printf("%s  %-18s %-24s %s %s\n", m.TS.Format("2006-01-02 15:04"),
				m.ChatJID, m.Type, truncate(firstNonEmpty(m.Text, m.Caption), 100), m.MediaPath)
		}
		fmt.Printf("%d hit(s)\n", len(hits))
		return
	}
	if cfg.exportChat != "" {
		if err := ExportChat(archive, cfg.exportChat, cfg.exportFormat, cfg.exportOut); err != nil {
			fatal("export:", err)
		}
		fmt.Println("exported to", cfg.exportOut)
		return
	}

	var tg *TelegramSender
	if cfg.telegramToken != "" && cfg.telegramChat != "" {
		tg = NewTelegramSender(cfg.telegramToken, cfg.telegramChat, cfg.telegramMaxMB*1024*1024, archive)
		go tg.Run(ctx)
		fmt.Println("Telegram forwarding:", cfg.telegramMode)
	}

	dbLog := waLog.Stdout("Database", cfg.logLevel, true)
	container, err := sqlstore.New(ctx, "sqlite3",
		"file:"+cfg.deviceDB+"?_pragma=foreign_keys(1)&_pragma=busy_timeout(5000)", dbLog)
	if err != nil {
		fatal("open device store:", err)
	}
	defer container.Close()
	device, err := container.GetFirstDevice(ctx)
	if err != nil {
		fatal("get device:", err)
	}

	client := whatsmeow.NewClient(device, waLog.Stdout("Client", cfg.logLevel, true))
	client.AddEventHandler(func(evt any) {
		handleEvent(ctx, client, archive, tg, cfg, evt)
	})

	marker := filepath.Join(filepath.Dir(cfg.mediaDir), "paired")
	if client.Store.ID != nil {
		_ = os.WriteFile(marker, []byte("1"), 0o600)
	}
	if cfg.serveAddr != "" {
		go func() {
			fmt.Println("UI server listening on", cfg.serveAddr)
			if err := ServeUI(ctx, cfg.serveAddr, cfg.serveToken, archive, client); err != nil {
				fmt.Println("ui server:", err)
			}
		}()
	}

	if client.Store.ID == nil {
		for {
			qrChan, err := client.GetQRChannel(ctx)
			if err != nil {
				fatal("qr channel:", err)
			}
			if err := client.Connect(); err != nil {
				fatal("connect:", err)
			}
			pairRequested, success := false, false
			for evt := range qrChan {
				switch evt.Event {
				case "code":
					if cfg.phone != "" {
						if !pairRequested {
							pairRequested = true
							go func() {
								code, err := client.PairPhone(ctx, cfg.phone, true,
									whatsmeow.PairClientChrome, "Chrome (Linux)")
								if err != nil {
									fmt.Println("PairPhone:", err)
									return
								}
								fmt.Printf("Pairing code: %s\n", code)
								fmt.Println("WhatsApp > Linked devices > Link with phone number (code expires in ~160s)")
							}()
						}
					} else {
						fmt.Println("Scan with WhatsApp > Linked devices:")
						qrterminal.GenerateHalfBlock(evt.Code, qr.L, os.Stdout)
					}
				case "success":
					success = true
				default:
					fmt.Println("Pairing:", evt.Event)
				}
			}
			if success || client.Store.ID != nil {
				fmt.Println("Paired. Archiving started.")
				_ = os.WriteFile(marker, []byte("1"), 0o600)
				break
			}
			fmt.Println("Pairing window expired, generating a new code…")
			client.Disconnect()
			select {
			case <-ctx.Done():
				return
			case <-time.After(2 * time.Second):
			}
		}
	} else {
		if err := client.Connect(); err != nil {
			fatal("connect:", err)
		}
	}

	<-ctx.Done()
	client.Disconnect()
}

func handleEvent(ctx context.Context, cli *whatsmeow.Client, a *Archive, tg *TelegramSender, cfg config, evt any) {
	switch v := evt.(type) {
	case *events.Message:
		processMessage(ctx, cli, a, tg, cfg, v)
	case *events.LoggedOut:
		fmt.Println("Logged out from WhatsApp; delete the device store and pair again.")
		_ = os.Remove(filepath.Join(filepath.Dir(cfg.mediaDir), "paired"))
	case *events.Connected:
		fmt.Println("Connected to WhatsApp.")
	case *events.Disconnected:
		fmt.Println("Disconnected; reconnecting…")
	}
}

func processMessage(ctx context.Context, cli *whatsmeow.Client, a *Archive, tg *TelegramSender, cfg config, v *events.Message) {
	if v.Message == nil {
		return
	}
	info := v.Info
	waID := string(info.ID)
	chat, sender := info.Chat.String(), info.Sender.String()

	// Revokes are recorded, but the original message is never deleted.
	if p := v.Message.GetProtocolMessage(); p != nil {
		if p.GetType() == waE2E.ProtocolMessage_REVOKE {
			_ = a.RecordEvent(waID, "revoke", p.GetKey().GetID())
			return
		}
		if edited := p.GetEditedMessage(); edited != nil {
			kind, text, caption := extractPrimaryText(edited)
			row := MessageRow{
				WAID:    waID + "#edit#" + strconv.FormatInt(time.Now().UnixMilli(), 10),
				ChatJID: chat, SenderJID: sender, PushName: info.PushName,
				FromMe: info.IsFromMe, TS: info.Timestamp,
				Type: "edit:" + kind, Text: text, Caption: caption, IsEdit: true,
			}
			storeAndForward(a, tg, cfg, row, nil)
			_ = a.RecordEvent(waID, "edit", text)
			return
		}
		// Other protocol messages (key distribution, history sync notices, …)
		// carry no user content: record them without polluting the chat UI.
		_ = a.RecordEvent(waID, "protocol", fmt.Sprint(p.GetType()))
		return
	}

	kind, text, caption := extractPrimaryText(v.Message)
	mtype := kind
	if v.IsViewOnce {
		mtype += ":viewonce"
	}
	isStatus := chat == "status@broadcast"
	if isStatus {
		mtype = "status:" + mtype
	}
	row := MessageRow{
		WAID: waID, ChatJID: chat, SenderJID: sender, PushName: info.PushName,
		FromMe: info.IsFromMe, TS: info.Timestamp, Type: mtype, Text: text,
		Caption: caption, ViewOnce: v.IsViewOnce, QuotedID: quotedID(v.Message),
		RawJSON: rawJSON(v.RawMessage),
	}

	var mi *mediaInfo
	if isMediaKind(kind) {
		var err error
		mi, err = downloadMedia(ctx, cli, v.Message)
		if err != nil {
			fmt.Println("media download:", err)
		}
	}
	storeAndForward(a, tg, cfg, row, mi)

	// Read receipts are off by default; CIRCEWA never sends presence/typing.
	if cfg.markRead && !info.IsFromMe && !isStatus {
		if err := cli.MarkRead(ctx, []types.MessageID{info.ID}, info.Timestamp, info.Chat, info.Sender); err != nil {
			fmt.Println("mark read:", err)
		}
	}
}

func storeAndForward(a *Archive, tg *TelegramSender, cfg config, row MessageRow, mi *mediaInfo) {
	if mi != nil && len(mi.data) > 0 && int64(len(mi.data)) <= cfg.mediaMaxMB*1024*1024 {
		hash, path, err := a.SaveMedia(mi.data, mi.mime, mi.ext, row.WAID, row.ChatJID, row.TS, row.Type)
		if err != nil {
			fmt.Println("save media:", err)
		} else {
			row.MediaHash, row.MediaPath, row.MediaMime = hash, path, mi.mime
			row.MediaSize = int64(len(mi.data))
		}
	}
	inserted, err := a.InsertMessage(row)
	if err != nil {
		fmt.Println("archive message:", err)
		return
	}
	if !inserted || tg == nil || !tg.Enabled() {
		return
	}
	if row.FromMe && !cfg.telegramIncludeFromMe {
		return
	}
	switch cfg.telegramMode {
	case "text", "both":
		if msg := firstNonEmpty(row.Text, row.Caption); msg != "" {
			_ = a.Enqueue("text", fmt.Sprintf("[%s] %s: %s", row.ChatJID, row.SenderJID, truncate(msg, 3500)), "", "")
		}
	}
	if cfg.telegramMode == "media" || cfg.telegramMode == "both" {
		if row.MediaPath != "" {
			_ = a.Enqueue("media", "", row.MediaPath,
				fmt.Sprintf("%s | %s | %s", row.Type, row.ChatJID, row.TS.Format(time.RFC3339)))
		}
	}
}

func rawJSON(m *waE2E.Message) string {
	if m == nil {
		return ""
	}
	b, err := protojson.MarshalOptions{UseProtoNames: true}.Marshal(m)
	if err != nil {
		return ""
	}
	return string(b)
}

func firstNonEmpty(vals ...string) string {
	for _, v := range vals {
		if v != "" {
			return v
		}
	}
	return ""
}

func runSelftest(ctx context.Context, a *Archive, cfg config) {
	row := MessageRow{
		WAID: "selftest-1", ChatJID: "123@s.whatsapp.net", SenderJID: "123@s.whatsapp.net",
		TS: time.Now(), Type: "text", Text: "hello archive selftest",
	}
	if _, err := a.InsertMessage(row); err != nil {
		fatal("insert:", err)
	}
	hash, path, err := a.SaveMedia([]byte("fake-image-bytes"), "image/jpeg", ".jpg",
		row.WAID, row.ChatJID, row.TS, "selftest")
	if err != nil {
		fatal("save media:", err)
	}
	found, err := a.Search("selftest", 5)
	if err != nil {
		fatal("search:", err)
	}
	container, err := sqlstore.New(ctx, "sqlite3",
		"file:"+cfg.deviceDB+"?_pragma=foreign_keys(1)&_pragma=busy_timeout(5000)", nil)
	if err != nil {
		fatal("device store:", err)
	}
	defer container.Close()
	device, err := container.GetFirstDevice(ctx)
	if err != nil {
		fatal("get device:", err)
	}
	messages, media, pending, _ := a.Stats()
	fmt.Printf("SELFTEST OK messages=%d media=%d pending=%d search_hits=%d media_hash=%s media_path=%s device_store_ok=true paired=%v\n",
		messages, media, pending, len(found), hash, path, device.ID != nil)
}

func parseFlags() config {
	home, _ := os.UserHomeDir()
	c := config{}
	flag.StringVar(&c.dataDir, "data-dir", envOr("WA_DATA_DIR", filepath.Join(home, "wa-bot-data")), "archive directory")
	flag.StringVar(&c.phone, "phone", envOr("WA_PHONE", ""), "phone number for pairing-code login (e.g. 9198...)")
	flag.StringVar(&c.logLevel, "log-level", envOr("WA_LOG_LEVEL", "INFO"), "whatsmeow log level (ERROR/WARN/INFO/DEBUG)")
	flag.BoolVar(&c.selftest, "selftest", false, "run local self-test and exit")
	flag.StringVar(&c.search, "search", "", "full-text search the archive and exit")
	flag.BoolVar(&c.stats, "stats", false, "print archive statistics and exit")
	flag.BoolVar(&c.markRead, "mark-read", false, "send read receipts (default: never)")
	flag.StringVar(&c.exportChat, "export-chat", "", "export one chat and exit")
	flag.StringVar(&c.exportFormat, "export-format", "html", "export format: html or json")
	flag.StringVar(&c.exportOut, "export-out", "circewa-export.html", "export output file")
	flag.StringVar(&c.dns, "dns", envOr("WA_DNS", ""), "comma-separated DNS servers, e.g. 8.8.8.8:53,1.1.1.1:53 (needed on Android)")
	flag.StringVar(&c.serveAddr, "serve", envOr("CIRCEWA_SERVE", ""), "serve the local UI on this address, e.g. 127.0.0.1:8765")
	flag.StringVar(&c.serveToken, "serve-token", envOr("CIRCEWA_SERVE_TOKEN", ""), "token required by the local UI API")
	flag.Parse()

	c.archiveDB = filepath.Join(c.dataDir, "archive.db")
	c.mediaDir = filepath.Join(c.dataDir, "media")
	c.deviceDB = filepath.Join(c.dataDir, "device.db")
	c.telegramToken = os.Getenv("TELEGRAM_BOT_TOKEN")
	c.telegramChat = os.Getenv("TELEGRAM_CHAT_ID")
	c.telegramMode = envOr("TELEGRAM_MODE", "off")
	c.telegramMaxMB = int64(envInt("TELEGRAM_MAX_MB", 49))
	c.mediaMaxMB = int64(envInt("MEDIA_MAX_MB", 200))
	c.telegramIncludeFromMe = envInt("TELEGRAM_INCLUDE_FROM_ME", 0) == 1
	if err := os.MkdirAll(c.dataDir, 0o700); err != nil {
		fatal("create data dir:", err)
	}
	return c
}

// setupTLS installs an embedded CA bundle as the fallback root pool. Android
// has no readable system CA directory, so Go's x509 verification would
// otherwise fail with "certificate signed by unknown authority".
func setupTLS() {
	pool := x509.NewCertPool()
	if pool.AppendCertsFromPEM(caBundle) {
		x509.SetFallbackRoots(pool)
	}
}

func setupDNS(servers string) {
	if servers == "" {
		return
	}
	list := strings.Split(servers, ",")
	net.DefaultResolver = &net.Resolver{
		PreferGo: true,
		Dial: func(ctx context.Context, network, _ string) (net.Conn, error) {
			var lastErr error
			for _, s := range list {
				s = strings.TrimSpace(s)
				if s == "" {
					continue
				}
				if !strings.Contains(s, ":") {
					s += ":53"
				}
				d := net.Dialer{Timeout: 5 * time.Second}
				conn, err := d.DialContext(ctx, "udp", s)
				if err == nil {
					return conn, nil
				}
				lastErr = err
			}
			if lastErr == nil {
				lastErr = fmt.Errorf("no DNS servers configured")
			}
			return nil, lastErr
		},
	}
}

func envOr(k, def string) string {
	if v := os.Getenv(k); v != "" {
		return v
	}
	return def
}

func envInt(k string, def int) int {
	if v := os.Getenv(k); v != "" {
		if n, err := strconv.Atoi(v); err == nil {
			return n
		}
	}
	return def
}

func fatal(args ...any) {
	fmt.Fprintln(os.Stderr, args...)
	os.Exit(1)
}
