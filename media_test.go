package main

import (
	"testing"

	"google.golang.org/protobuf/proto"

	"go.mau.fi/whatsmeow/proto/waE2E"
)

func TestExtractPrimaryText(t *testing.T) {
	tests := []struct {
		name        string
		msg         *waE2E.Message
		wantKind    string
		wantText    string
		wantCaption string
	}{
		{"nil", nil, "unknown", "", ""},
		{"conversation", &waE2E.Message{Conversation: proto.String("hi there")}, "text", "hi there", ""},
		{"extended", &waE2E.Message{ExtendedTextMessage: &waE2E.ExtendedTextMessage{Text: proto.String("long text")}}, "text", "long text", ""},
		{"image", &waE2E.Message{ImageMessage: &waE2E.ImageMessage{Caption: proto.String("photo cap")}}, "image", "", "photo cap"},
		{"video", &waE2E.Message{VideoMessage: &waE2E.VideoMessage{Caption: proto.String("video cap")}}, "video", "", "video cap"},
		{"audio", &waE2E.Message{AudioMessage: &waE2E.AudioMessage{}}, "audio", "", ""},
		{"document", &waE2E.Message{DocumentMessage: &waE2E.DocumentMessage{}}, "document", "", ""},
		{"sticker", &waE2E.Message{StickerMessage: &waE2E.StickerMessage{}}, "sticker", "", ""},
		{"protocol", &waE2E.Message{ProtocolMessage: &waE2E.ProtocolMessage{}}, "protocol", "", ""},
		{"reaction", &waE2E.Message{ReactionMessage: &waE2E.ReactionMessage{Text: proto.String("👍")}}, "reaction", "👍", ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			kind, text, caption := extractPrimaryText(tt.msg)
			if kind != tt.wantKind || text != tt.wantText || caption != tt.wantCaption {
				t.Fatalf("got (%q, %q, %q); want (%q, %q, %q)",
					kind, text, caption, tt.wantKind, tt.wantText, tt.wantCaption)
			}
		})
	}
}

func TestIsMediaKind(t *testing.T) {
	for _, k := range []string{"image", "video", "audio", "document", "sticker"} {
		if !isMediaKind(k) {
			t.Errorf("isMediaKind(%q) = false; want true", k)
		}
	}
	for _, k := range []string{"text", "protocol", "reaction", "unknown"} {
		if isMediaKind(k) {
			t.Errorf("isMediaKind(%q) = true; want false", k)
		}
	}
}

func TestExtFor(t *testing.T) {
	if got := extFor("image/jpeg", ".jpg"); got != ".jpg" {
		t.Errorf("jpeg = %q; want .jpg", got)
	}
	if got := extFor("", ".mp4"); got != ".mp4" {
		t.Errorf("empty = %q; want .mp4", got)
	}
	if got := extFor("application/x-unknown-type", ".bin"); got != ".bin" {
		t.Errorf("unknown = %q; want .bin", got)
	}
}

func TestQuotedID(t *testing.T) {
	m := &waE2E.Message{ExtendedTextMessage: &waE2E.ExtendedTextMessage{
		ContextInfo: &waE2E.ContextInfo{StanzaID: proto.String("quoted-1")},
	}}
	if got := quotedID(m); got != "quoted-1" {
		t.Fatalf("quotedID = %q; want quoted-1", got)
	}
	if got := quotedID(nil); got != "" {
		t.Fatalf("quotedID(nil) = %q; want empty", got)
	}
}
