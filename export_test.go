package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func seedChat(t *testing.T, a *Archive) {
	t.Helper()
	base := time.Unix(1_700_000_000, 0)
	for i, row := range []MessageRow{
		{WAID: "m1", ChatJID: "42@s.whatsapp.net", SenderJID: "42@s.whatsapp.net", TS: base, Type: "text", Text: "hello <b>world</b>"},
		{WAID: "m2", ChatJID: "42@s.whatsapp.net", SenderJID: "42@s.whatsapp.net", TS: base.Add(time.Minute), Type: "image:viewonce", Caption: "once", ViewOnce: true},
		{WAID: "m3", ChatJID: "99@s.whatsapp.net", SenderJID: "99@s.whatsapp.net", TS: base, Type: "text", Text: "other chat"},
	} {
		if _, err := a.InsertMessage(row); err != nil {
			t.Fatalf("seed %d: %v", i, err)
		}
	}
}

func TestMessagesByChat(t *testing.T) {
	a := newTestArchive(t)
	seedChat(t, a)
	msgs, err := a.MessagesByChat("42@s.whatsapp.net", 100)
	if err != nil {
		t.Fatal(err)
	}
	if len(msgs) != 2 || msgs[0].WAID != "m1" || msgs[1].WAID != "m2" {
		t.Fatalf("got %+v", msgs)
	}
}

func TestExportChatJSON(t *testing.T) {
	a := newTestArchive(t)
	seedChat(t, a)
	out := filepath.Join(t.TempDir(), "chat.json")
	if err := ExportChat(a, "42@s.whatsapp.net", "json", out); err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(out)
	if err != nil {
		t.Fatal(err)
	}
	var rows []MessageRow
	if err := json.Unmarshal(b, &rows); err != nil {
		t.Fatalf("invalid json: %v", err)
	}
	if len(rows) != 2 || rows[0].Text != "hello <b>world</b>" || !rows[1].ViewOnce {
		t.Fatalf("rows = %+v", rows)
	}
}

func TestExportChatHTML(t *testing.T) {
	a := newTestArchive(t)
	seedChat(t, a)
	out := filepath.Join(t.TempDir(), "chat.html")
	if err := ExportChat(a, "42@s.whatsapp.net", "html", out); err != nil {
		t.Fatal(err)
	}
	b, _ := os.ReadFile(out)
	page := string(b)
	if !strings.Contains(page, "hello &lt;b&gt;world&lt;/b&gt;") {
		t.Fatalf("html not escaped: %s", page)
	}
	if strings.Contains(page, "other chat") {
		t.Fatal("export leaked another chat")
	}
}

func TestExportChatUnknownFormat(t *testing.T) {
	a := newTestArchive(t)
	if err := ExportChat(a, "42@s.whatsapp.net", "xml", filepath.Join(t.TempDir(), "x")); err == nil {
		t.Fatal("expected an error for unknown format")
	}
}
