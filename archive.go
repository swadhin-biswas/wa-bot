package main

import (
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
	"time"
)

// Archive is the permanent message/media store. It is append-only: revokes and
// edits are recorded as events, originals are never deleted.
type Archive struct {
	db       *sql.DB
	mediaDir string
}

type MessageRow struct {
	WAID      string
	ChatJID   string
	SenderJID string
	PushName  string
	FromMe    bool
	TS        time.Time
	Type      string
	Text      string
	Caption   string
	MediaHash string
	MediaPath string
	MediaMime string
	MediaSize int64
	ViewOnce  bool
	IsEdit    bool
	QuotedID  string
	RawJSON   string
}

type OutboxItem struct {
	ID       int64
	Kind     string
	Payload  string
	FilePath string
	Caption  string
	Attempts int
}

func OpenArchive(dbPath, mediaDir string) (*Archive, error) {
	if err := os.MkdirAll(mediaDir, 0o700); err != nil {
		return nil, err
	}
	db, err := sql.Open("sqlite", "file:"+dbPath+"?_pragma=journal_mode(WAL)&_pragma=busy_timeout(5000)&_pragma=synchronous(NORMAL)")
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	schema := `
CREATE TABLE IF NOT EXISTS messages(
  wa_id TEXT PRIMARY KEY,
  chat_jid TEXT, sender_jid TEXT, push_name TEXT, from_me INTEGER, ts INTEGER,
  type TEXT, text TEXT, caption TEXT,
  media_hash TEXT, media_path TEXT, media_mime TEXT, media_size INTEGER,
  view_once INTEGER DEFAULT 0, is_edit INTEGER DEFAULT 0,
  quoted_id TEXT, raw_json TEXT, inserted_ts INTEGER
);
CREATE INDEX IF NOT EXISTS idx_messages_chat ON messages(chat_jid, ts);
CREATE INDEX IF NOT EXISTS idx_messages_ts ON messages(ts);
CREATE TABLE IF NOT EXISTS media(
  hash TEXT PRIMARY KEY, path TEXT, mime TEXT, size INTEGER,
  wa_id TEXT, chat_jid TEXT, ts INTEGER, origin TEXT
);
CREATE TABLE IF NOT EXISTS events(
  id INTEGER PRIMARY KEY AUTOINCREMENT, wa_id TEXT, kind TEXT, payload TEXT, ts INTEGER
);
CREATE TABLE IF NOT EXISTS outbox(
  id INTEGER PRIMARY KEY AUTOINCREMENT, kind TEXT, payload TEXT, file_path TEXT,
  caption TEXT, status TEXT DEFAULT 'pending', attempts INTEGER DEFAULT 0,
  error TEXT, created_ts INTEGER
);
CREATE VIRTUAL TABLE IF NOT EXISTS messages_fts USING fts5(wa_id UNINDEXED, text, caption);
`
	if _, err := db.Exec(schema); err != nil {
		return nil, err
	}
	// Migration for archives created before push_name existed.
	var hasPushName int
	_ = db.QueryRow(`SELECT COUNT(*) FROM pragma_table_info('messages') WHERE name = 'push_name'`).Scan(&hasPushName)
	if hasPushName == 0 {
		if _, err := db.Exec(`ALTER TABLE messages ADD COLUMN push_name TEXT`); err != nil {
			return nil, err
		}
	}
	// Drop empty protocol/system rows stored by older builds, then resync FTS.
	if _, err := db.Exec(`DELETE FROM messages
		WHERE type IN ('protocol','other')
		  AND COALESCE(text,'') = '' AND COALESCE(caption,'') = ''
		  AND COALESCE(media_hash,'') = ''`); err != nil {
		return nil, err
	}
	if _, err := db.Exec(`DELETE FROM messages_fts WHERE wa_id NOT IN (SELECT wa_id FROM messages)`); err != nil {
		return nil, err
	}
	return &Archive{db: db, mediaDir: mediaDir}, nil
}

func (a *Archive) Close() error { return a.db.Close() }

// InsertMessage stores a message. It returns true when the row was new.
func (a *Archive) InsertMessage(m MessageRow) (bool, error) {
	raw := m.RawJSON
	if len(raw) > 200_000 {
		raw = raw[:200_000] + "…(truncated)"
	}
	res, err := a.db.Exec(`INSERT OR IGNORE INTO messages
		(wa_id, chat_jid, sender_jid, push_name, from_me, ts, type, text, caption,
		 media_hash, media_path, media_mime, media_size, view_once, is_edit,
		 quoted_id, raw_json, inserted_ts)
		VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)`,
		m.WAID, m.ChatJID, m.SenderJID, m.PushName, boolInt(m.FromMe), m.TS.UnixMilli(),
		m.Type, m.Text, m.Caption, m.MediaHash, m.MediaPath, m.MediaMime,
		m.MediaSize, boolInt(m.ViewOnce), boolInt(m.IsEdit), m.QuotedID,
		raw, time.Now().UnixMilli())
	if err != nil {
		return false, err
	}
	n, _ := res.RowsAffected()
	if n > 0 && (m.Text != "" || m.Caption != "") {
		if _, err := a.db.Exec(`INSERT INTO messages_fts(wa_id, text, caption) VALUES (?,?,?)`,
			m.WAID, m.Text, m.Caption); err != nil {
			return true, err
		}
	}
	return n > 0, nil
}

// SaveMedia writes bytes under media/yyyy/mm/<hash><ext> and records it.
func (a *Archive) SaveMedia(data []byte, mimeType, ext, waID, chatJID string, ts time.Time, origin string) (hash, path string, err error) {
	sum := sha256.Sum256(data)
	hash = hex.EncodeToString(sum[:])
	dir := filepath.Join(a.mediaDir, ts.Format("2006"), ts.Format("01"))
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", "", err
	}
	path = filepath.Join(dir, hash+ext)
	if _, statErr := os.Stat(path); statErr != nil {
		if err := os.WriteFile(path, data, 0o600); err != nil {
			return "", "", err
		}
	}
	_, err = a.db.Exec(`INSERT OR IGNORE INTO media(hash, path, mime, size, wa_id, chat_jid, ts, origin)
		VALUES (?,?,?,?,?,?,?,?)`, hash, path, mimeType, len(data), waID, chatJID, ts.UnixMilli(), origin)
	return hash, path, err
}

func (a *Archive) RecordEvent(waID, kind, payload string) error {
	_, err := a.db.Exec(`INSERT INTO events(wa_id, kind, payload, ts) VALUES (?,?,?,?)`,
		waID, kind, payload, time.Now().UnixMilli())
	return err
}

func (a *Archive) Enqueue(kind, payload, filePath, caption string) error {
	_, err := a.db.Exec(`INSERT INTO outbox(kind, payload, file_path, caption, created_ts)
		VALUES (?,?,?,?,?)`, kind, payload, filePath, caption, time.Now().UnixMilli())
	return err
}

func (a *Archive) PendingOutbox(limit int) ([]OutboxItem, error) {
	rows, err := a.db.Query(`SELECT id, kind, COALESCE(payload,''), COALESCE(file_path,''),
		COALESCE(caption,''), attempts FROM outbox
		WHERE status = 'pending' AND attempts < 5 ORDER BY id LIMIT ?`, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var items []OutboxItem
	for rows.Next() {
		var it OutboxItem
		if err := rows.Scan(&it.ID, &it.Kind, &it.Payload, &it.FilePath, &it.Caption, &it.Attempts); err != nil {
			return nil, err
		}
		items = append(items, it)
	}
	return items, rows.Err()
}

func (a *Archive) MarkOutbox(id int64, status, errMsg string) error {
	_, err := a.db.Exec(`UPDATE outbox SET status = ?, error = ?,
		attempts = attempts + CASE WHEN ? = 'pending' THEN 1 ELSE 0 END WHERE id = ?`,
		status, errMsg, status, id)
	return err
}

func (a *Archive) Stats() (messages, media, pending int, err error) {
	err = a.db.QueryRow(`SELECT COUNT(*) FROM messages`).Scan(&messages)
	if err != nil {
		return
	}
	err = a.db.QueryRow(`SELECT COUNT(*) FROM media`).Scan(&media)
	if err != nil {
		return
	}
	err = a.db.QueryRow(`SELECT COUNT(*) FROM outbox WHERE status='pending'`).Scan(&pending)
	return
}

func (a *Archive) Search(query string, limit int) ([]MessageRow, error) {
	rows, err := a.db.Query(`SELECT m.wa_id, m.chat_jid, m.sender_jid, m.from_me, m.ts, m.type,
		COALESCE(m.text,''), COALESCE(m.caption,''), COALESCE(m.media_path,''), m.view_once
		FROM messages_fts f JOIN messages m ON m.wa_id = f.wa_id
		WHERE messages_fts MATCH ? ORDER BY m.ts DESC LIMIT ?`, query, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []MessageRow
	for rows.Next() {
		var m MessageRow
		var ts int64
		var fromMe, viewOnce int
		if err := rows.Scan(&m.WAID, &m.ChatJID, &m.SenderJID, &fromMe, &ts, &m.Type,
			&m.Text, &m.Caption, &m.MediaPath, &viewOnce); err != nil {
			return nil, err
		}
		m.FromMe, m.ViewOnce = fromMe == 1, viewOnce == 1
		m.TS = time.UnixMilli(ts)
		out = append(out, m)
	}
	return out, rows.Err()
}

func boolInt(b bool) int {
	if b {
		return 1
	}
	return 0
}

func (a *Archive) MessagesByChat(chat string, limit int) ([]MessageRow, error) {
	rows, err := a.db.Query(`SELECT wa_id, chat_jid, sender_jid, from_me, ts, type,
		COALESCE(text,''), COALESCE(caption,''), COALESCE(media_path,''), COALESCE(media_mime,''), view_once
		FROM messages WHERE chat_jid = ? ORDER BY ts ASC LIMIT ?`, chat, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []MessageRow
	for rows.Next() {
		var m MessageRow
		var ts int64
		var fromMe, viewOnce int
		if err := rows.Scan(&m.WAID, &m.ChatJID, &m.SenderJID, &fromMe, &ts, &m.Type,
			&m.Text, &m.Caption, &m.MediaPath, &m.MediaMime, &viewOnce); err != nil {
			return nil, err
		}
		m.FromMe, m.ViewOnce = fromMe == 1, viewOnce == 1
		m.TS = time.UnixMilli(ts)
		out = append(out, m)
	}
	return out, rows.Err()
}

func (a *Archive) String() string {
	return fmt.Sprintf("Archive(%s)", a.mediaDir)
}
