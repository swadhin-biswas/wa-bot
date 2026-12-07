package main

import (
	"path/filepath"
	"testing"
	"time"
)

func newTestArchive(t *testing.T) *Archive {
	t.Helper()
	dir := t.TempDir()
	a, err := OpenArchive(filepath.Join(dir, "archive.db"), filepath.Join(dir, "media"))
	if err != nil {
		t.Fatalf("OpenArchive: %v", err)
	}
	t.Cleanup(func() { _ = a.Close() })
	return a
}

func TestInsertMessageIsIdempotent(t *testing.T) {
	a := newTestArchive(t)
	row := MessageRow{
		WAID: "msg-1", ChatJID: "111@s.whatsapp.net", SenderJID: "111@s.whatsapp.net",
		TS: time.Unix(1_700_000_000, 0), Type: "text", Text: "hello searchable world",
	}
	inserted, err := a.InsertMessage(row)
	if err != nil || !inserted {
		t.Fatalf("first insert = %v, %v; want true, nil", inserted, err)
	}
	inserted, err = a.InsertMessage(row)
	if err != nil || inserted {
		t.Fatalf("second insert = %v, %v; want false, nil", inserted, err)
	}
	messages, _, _, err := a.Stats()
	if err != nil || messages != 1 {
		t.Fatalf("stats messages = %d, %v; want 1", messages, err)
	}
}

func TestSearchFindsArchivedText(t *testing.T) {
	a := newTestArchive(t)
	if _, err := a.InsertMessage(MessageRow{
		WAID: "msg-search", ChatJID: "1@s.whatsapp.net", TS: time.Now(),
		Type: "text", Text: "the quick brown fox", Caption: "jumps over the lazy dog",
	}); err != nil {
		t.Fatal(err)
	}
	hits, err := a.Search("brown", 10)
	if err != nil {
		t.Fatalf("Search: %v", err)
	}
	if len(hits) != 1 || hits[0].WAID != "msg-search" {
		t.Fatalf("hits = %+v; want one msg-search", hits)
	}
	if hits, _ := a.Search("nonexistentterm", 10); len(hits) != 0 {
		t.Fatalf("unexpected hits: %+v", hits)
	}
}

func TestSaveMediaDeduplicatesByHash(t *testing.T) {
	a := newTestArchive(t)
	ts := time.Now()
	h1, p1, err := a.SaveMedia([]byte("same-bytes"), "image/jpeg", ".jpg", "m1", "1@s.whatsapp.net", ts, "test")
	if err != nil {
		t.Fatal(err)
	}
	h2, p2, err := a.SaveMedia([]byte("same-bytes"), "image/jpeg", ".jpg", "m2", "1@s.whatsapp.net", ts, "test")
	if err != nil {
		t.Fatal(err)
	}
	if h1 != h2 || p1 != p2 {
		t.Fatalf("expected dedupe: %s/%s vs %s/%s", h1, p1, h2, p2)
	}
	_, media, _, err := a.Stats()
	if err != nil || media != 1 {
		t.Fatalf("media = %d, %v; want 1", media, err)
	}
}

func TestOutboxLifecycle(t *testing.T) {
	a := newTestArchive(t)
	if err := a.Enqueue("text", "hello", "", ""); err != nil {
		t.Fatal(err)
	}
	items, err := a.PendingOutbox(10)
	if err != nil || len(items) != 1 {
		t.Fatalf("pending = %+v, %v; want 1", items, err)
	}
	if err := a.MarkOutbox(items[0].ID, "sent", ""); err != nil {
		t.Fatal(err)
	}
	if items, _ := a.PendingOutbox(10); len(items) != 0 {
		t.Fatalf("still pending: %+v", items)
	}
}

func TestRecordEvent(t *testing.T) {
	a := newTestArchive(t)
	if err := a.RecordEvent("msg-1", "revoke", "msg-1"); err != nil {
		t.Fatal(err)
	}
	var kind string
	if err := a.db.QueryRow(`SELECT kind FROM events WHERE wa_id = 'msg-1'`).Scan(&kind); err != nil {
		t.Fatal(err)
	}
	if kind != "revoke" {
		t.Fatalf("kind = %q; want revoke", kind)
	}
}
