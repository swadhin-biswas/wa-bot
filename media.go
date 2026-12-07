package main

import (
	"context"
	"mime"
	"strings"

	"go.mau.fi/whatsmeow"
	"go.mau.fi/whatsmeow/proto/waE2E"
)

type mediaInfo struct {
	data []byte
	mime string
	ext  string
	name string
}

// extractPrimaryText classifies a message and pulls its text/caption.
func extractPrimaryText(m *waE2E.Message) (kind, text, caption string) {
	switch {
	case m == nil:
		return "unknown", "", ""
	case m.GetConversation() != "":
		return "text", m.GetConversation(), ""
	case m.GetExtendedTextMessage() != nil:
		return "text", m.GetExtendedTextMessage().GetText(), ""
	case m.GetImageMessage() != nil:
		return "image", "", m.GetImageMessage().GetCaption()
	case m.GetVideoMessage() != nil:
		return "video", "", m.GetVideoMessage().GetCaption()
	case m.GetAudioMessage() != nil:
		return "audio", "", ""
	case m.GetDocumentMessage() != nil:
		return "document", "", m.GetDocumentMessage().GetCaption()
	case m.GetStickerMessage() != nil:
		return "sticker", "", ""
	case m.GetLocationMessage() != nil:
		return "location", "", ""
	case m.GetContactMessage() != nil:
		return "contact", "", ""
	case m.GetPollCreationMessage() != nil, m.GetPollCreationMessageV2() != nil, m.GetPollCreationMessageV3() != nil:
		return "poll", "", ""
	case m.GetReactionMessage() != nil:
		return "reaction", m.GetReactionMessage().GetText(), ""
	case m.GetProtocolMessage() != nil:
		return "protocol", "", ""
	default:
		return "other", "", ""
	}
}

func isMediaKind(kind string) bool {
	switch kind {
	case "image", "video", "audio", "document", "sticker":
		return true
	}
	return false
}

// downloadMedia downloads the first media payload of the (already unwrapped) message.
func downloadMedia(ctx context.Context, cli *whatsmeow.Client, m *waE2E.Message) (*mediaInfo, error) {
	mi := &mediaInfo{}
	var err error
	switch {
	case m.GetImageMessage() != nil:
		im := m.GetImageMessage()
		mi.data, err = cli.Download(ctx, im)
		mi.mime = im.GetMimetype()
		mi.ext = extFor(mi.mime, ".jpg")
	case m.GetVideoMessage() != nil:
		vm := m.GetVideoMessage()
		mi.data, err = cli.Download(ctx, vm)
		mi.mime = vm.GetMimetype()
		mi.ext = extFor(mi.mime, ".mp4")
	case m.GetAudioMessage() != nil:
		am := m.GetAudioMessage()
		mi.data, err = cli.Download(ctx, am)
		mi.mime = am.GetMimetype()
		mi.ext = extFor(mi.mime, ".ogg")
	case m.GetDocumentMessage() != nil:
		dm := m.GetDocumentMessage()
		mi.data, err = cli.Download(ctx, dm)
		mi.mime = dm.GetMimetype()
		mi.name = dm.GetFileName()
		mi.ext = extFor(mi.mime, ".bin")
	case m.GetStickerMessage() != nil:
		sm := m.GetStickerMessage()
		mi.data, err = cli.Download(ctx, sm)
		mi.mime = sm.GetMimetype()
		mi.ext = extFor(mi.mime, ".webp")
	default:
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if mi.ext == "" {
		mi.ext = ".bin"
	}
	return mi, nil
}

func extFor(mimeType, fallback string) string {
	if mimeType == "" {
		return fallback
	}
	base := strings.Split(mimeType, ";")[0]
	exts, err := mime.ExtensionsByType(base)
	if err == nil && len(exts) > 0 {
		for _, e := range exts {
			if e == fallback {
				return fallback
			}
		}
		return exts[0]
	}
	return fallback
}

// quotedID returns the ID of the message this one replies to, when present.
func quotedID(m *waE2E.Message) string {
	if m == nil {
		return ""
	}
	if ci := m.GetExtendedTextMessage().GetContextInfo(); ci != nil {
		return ci.GetStanzaID()
	}
	if ci := m.GetImageMessage().GetContextInfo(); ci != nil {
		return ci.GetStanzaID()
	}
	if ci := m.GetVideoMessage().GetContextInfo(); ci != nil {
		return ci.GetStanzaID()
	}
	if ci := m.GetDocumentMessage().GetContextInfo(); ci != nil {
		return ci.GetStanzaID()
	}
	return ""
}
