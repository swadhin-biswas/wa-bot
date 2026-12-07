package main

import (
	"context"
	_ "embed"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"strconv"
	"time"

	"go.mau.fi/whatsmeow"
	"go.mau.fi/whatsmeow/proto/waE2E"
	"go.mau.fi/whatsmeow/types"
	"google.golang.org/protobuf/proto"
)

//go:embed web/index.html
var indexHTML []byte

// ServeUI exposes the archive to the in-app WebView over loopback only.
// Every /api route requires the token passed with -serve-token.
func ServeUI(ctx context.Context, addr, token string, a *Archive, cli *whatsmeow.Client) error {
	ln, err := net.Listen("tcp", addr)
	if err != nil {
		return err
	}
	s := &uiServer{a: a, cli: cli, token: token}
	mux := http.NewServeMux()
	mux.HandleFunc("/", s.index)
	mux.HandleFunc("/api/status", s.auth(s.status))
	mux.HandleFunc("/api/chats", s.auth(s.chats))
	mux.HandleFunc("/api/messages", s.auth(s.messages))
	mux.HandleFunc("/api/send", s.auth(s.send))
	mux.HandleFunc("/api/search", s.auth(s.search))
	mux.HandleFunc("/api/media", s.auth(s.media))
	srv := &http.Server{Handler: mux}
	go func() {
		<-ctx.Done()
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		_ = srv.Shutdown(shutdownCtx)
	}()
	return srv.Serve(ln)
}

type uiServer struct {
	a     *Archive
	cli   *whatsmeow.Client
	token string
}

func (s *uiServer) auth(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if s.token != "" &&
			r.URL.Query().Get("token") != s.token &&
			r.Header.Get("X-Auth") != s.token {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		next(w, r)
	}
}

func (s *uiServer) index(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path != "/" {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	_, _ = w.Write(indexHTML)
}

func (s *uiServer) status(w http.ResponseWriter, r *http.Request) {
	messages, media, pending, _ := s.a.Stats()
	writeJSON(w, map[string]any{
		"paired":    s.cli.Store.ID != nil,
		"connected": s.cli.IsConnected(),
		"messages":  messages,
		"media":     media,
		"pending":   pending,
	})
}

type chatJSON struct {
	Chat     string `json:"chat"`
	LastTS   int64  `json:"last_ts"`
	Count    int    `json:"count"`
	LastText string `json:"last_text"`
	LastType string `json:"last_type"`
	LastPush string `json:"last_push"`
}

func (s *uiServer) chats(w http.ResponseWriter, r *http.Request) {
	rows, err := s.a.db.Query(`SELECT m.chat_jid, MAX(m.ts), COUNT(*),
		(SELECT COALESCE(NULLIF(x.text,''), x.caption, x.type) FROM messages x
		 WHERE x.chat_jid = m.chat_jid ORDER BY x.ts DESC LIMIT 1),
		(SELECT x.type FROM messages x
		 WHERE x.chat_jid = m.chat_jid ORDER BY x.ts DESC LIMIT 1),
		COALESCE((SELECT NULLIF(x.push_name,'') FROM messages x
		 WHERE x.chat_jid = m.chat_jid AND COALESCE(x.push_name,'') <> ''
		 ORDER BY x.ts DESC LIMIT 1), '')
		FROM messages m GROUP BY m.chat_jid ORDER BY MAX(m.ts) DESC LIMIT 500`)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	defer rows.Close()
	out := []chatJSON{}
	for rows.Next() {
		var c chatJSON
		if err := rows.Scan(&c.Chat, &c.LastTS, &c.Count, &c.LastText, &c.LastType, &c.LastPush); err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		out = append(out, c)
	}
	writeJSON(w, out)
}

type messageJSON struct {
	WAID      string `json:"wa_id"`
	Chat      string `json:"chat"`
	Sender    string `json:"sender"`
	PushName  string `json:"push_name,omitempty"`
	Type      string `json:"type"`
	Text      string `json:"text"`
	Caption   string `json:"caption"`
	MediaHash string `json:"media_hash,omitempty"`
	MediaMime string `json:"media_mime,omitempty"`
	FromMe    bool   `json:"from_me"`
	ViewOnce  bool   `json:"view_once"`
	Revoked   bool   `json:"revoked"`
	TS        int64  `json:"ts"`
}

func (s *uiServer) messages(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	chat := q.Get("chat")
	if chat == "" {
		http.Error(w, "chat required", http.StatusBadRequest)
		return
	}
	limit, _ := strconv.Atoi(q.Get("limit"))
	if limit <= 0 || limit > 500 {
		limit = 100
	}
	before, _ := strconv.ParseInt(q.Get("before"), 10, 64)

	query := `SELECT wa_id, chat_jid, sender_jid, COALESCE(push_name,''), from_me, ts, type, COALESCE(text,''),
		COALESCE(caption,''), COALESCE(media_hash,''), COALESCE(media_mime,''), view_once
		FROM messages WHERE chat_jid = ?`
	args := []any{chat}
	if before > 0 {
		query += ` AND ts < ?`
		args = append(args, before)
	}
	query += ` ORDER BY ts DESC LIMIT ?`
	args = append(args, limit)
	rows, err := s.a.db.Query(query, args...)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	defer rows.Close()
	var out []messageJSON
	for rows.Next() {
		var m messageJSON
		var fromMe, viewOnce int
		if err := rows.Scan(&m.WAID, &m.Chat, &m.Sender, &m.PushName, &fromMe, &m.TS, &m.Type,
			&m.Text, &m.Caption, &m.MediaHash, &m.MediaMime, &viewOnce); err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		m.FromMe, m.ViewOnce = fromMe == 1, viewOnce == 1
		out = append(out, m)
	}
	// newest-first query -> chronological for the UI
	for i, j := 0, len(out)-1; i < j; i, j = i+1, j-1 {
		out[i], out[j] = out[j], out[i]
	}
	revoked := map[string]bool{}
	rrows, err := s.a.db.Query(`SELECT wa_id FROM events WHERE kind = 'revoke'`)
	if err == nil {
		for rrows.Next() {
			var id string
			if rrows.Scan(&id) == nil {
				revoked[id] = true
			}
		}
		rrows.Close()
	}
	for i := range out {
		out[i].Revoked = revoked[out[i].WAID]
	}
	writeJSON(w, out)
}

func (s *uiServer) send(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "POST required", http.StatusMethodNotAllowed)
		return
	}
	var req struct {
		Chat string `json:"chat"`
		Text string `json:"text"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil || req.Chat == "" || req.Text == "" {
		http.Error(w, "chat and text required", http.StatusBadRequest)
		return
	}
	if !s.cli.IsConnected() {
		http.Error(w, "not connected", http.StatusServiceUnavailable)
		return
	}
	jid, err := types.ParseJID(req.Chat)
	if err != nil {
		http.Error(w, "bad chat jid", http.StatusBadRequest)
		return
	}
	resp, err := s.cli.SendMessage(r.Context(), jid,
		&waE2E.Message{Conversation: proto.String(req.Text)})
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	sender := "me"
	if s.cli.Store.ID != nil {
		sender = s.cli.Store.ID.String()
	}
	_, _ = s.a.InsertMessage(MessageRow{
		WAID: string(resp.ID), ChatJID: jid.String(), SenderJID: sender,
		FromMe: true, TS: resp.Timestamp, Type: "text", Text: req.Text,
	})
	writeJSON(w, map[string]any{"ok": true, "id": resp.ID})
}

func (s *uiServer) search(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query().Get("q")
	if q == "" {
		http.Error(w, "q required", http.StatusBadRequest)
		return
	}
	hits, err := s.a.Search(q, 50)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	out := make([]messageJSON, 0, len(hits))
	for _, m := range hits {
		out = append(out, messageJSON{
			WAID: m.WAID, Chat: m.ChatJID, Sender: m.SenderJID, PushName: m.PushName,
			Type: m.Type, Text: m.Text, Caption: m.Caption, MediaHash: m.MediaHash,
			MediaMime: m.MediaMime, FromMe: m.FromMe, ViewOnce: m.ViewOnce,
			TS: m.TS.UnixMilli(),
		})
	}
	writeJSON(w, out)
}

func (s *uiServer) media(w http.ResponseWriter, r *http.Request) {
	hash := r.URL.Query().Get("hash")
	var path, mimeType string
	err := s.a.db.QueryRow(`SELECT path, mime FROM media WHERE hash = ?`, hash).Scan(&path, &mimeType)
	if err != nil || path == "" {
		http.NotFound(w, r)
		return
	}
	if mimeType != "" {
		w.Header().Set("Content-Type", mimeType)
	}
	if dl := r.URL.Query().Get("download"); dl != "" {
		w.Header().Set("Content-Disposition", fmt.Sprintf(`attachment; filename="%s"`, dl))
	}
	http.ServeFile(w, r, path)
}

func writeJSON(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(v)
}
