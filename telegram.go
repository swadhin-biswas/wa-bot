package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"os"
	"path/filepath"
	"time"
)

// TelegramSender drains the outbox to your own bot.
type TelegramSender struct {
	token    string
	chatID   string
	maxBytes int64
	archive  *Archive
	client   *http.Client
}

func NewTelegramSender(token, chatID string, maxBytes int64, a *Archive) *TelegramSender {
	return &TelegramSender{
		token: token, chatID: chatID, maxBytes: maxBytes, archive: a,
		client: &http.Client{Timeout: 3 * time.Minute},
	}
}

func (t *TelegramSender) Enabled() bool { return t.token != "" && t.chatID != "" }

func (t *TelegramSender) Run(ctx context.Context) {
	ticker := time.NewTicker(5 * time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			t.flush()
		}
	}
}

func (t *TelegramSender) flush() {
	items, err := t.archive.PendingOutbox(10)
	if err != nil {
		return
	}
	for _, it := range items {
		var sendErr error
		switch it.Kind {
		case "text":
			sendErr = t.sendText(it.Payload)
		case "media":
			info, statErr := os.Stat(it.FilePath)
			if statErr != nil {
				_ = t.archive.MarkOutbox(it.ID, "missing", statErr.Error())
				continue
			}
			if info.Size() > t.maxBytes {
				_ = t.archive.MarkOutbox(it.ID, "too_large", fmt.Sprintf("%d bytes", info.Size()))
				continue
			}
			sendErr = t.sendDocument(it.FilePath, it.Caption)
		default:
			_ = t.archive.MarkOutbox(it.ID, "unknown_kind", it.Kind)
			continue
		}
		if sendErr != nil {
			_ = t.archive.MarkOutbox(it.ID, "pending", sendErr.Error())
		} else {
			_ = t.archive.MarkOutbox(it.ID, "sent", "")
		}
	}
}

func (t *TelegramSender) api(method string) string {
	return fmt.Sprintf("https://api.telegram.org/bot%s/%s", t.token, method)
}

func (t *TelegramSender) sendText(text string) error {
	form := map[string]string{"chat_id": t.chatID, "text": text}
	body, _ := json.Marshal(form)
	resp, err := t.client.Post(t.api("sendMessage"), "application/json", bytes.NewReader(body))
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
	if resp.StatusCode != 200 {
		return fmt.Errorf("telegram %d: %s", resp.StatusCode, b)
	}
	return nil
}

func (t *TelegramSender) sendDocument(path, caption string) error {
	var buf bytes.Buffer
	w := multipart.NewWriter(&buf)
	_ = w.WriteField("chat_id", t.chatID)
	if caption != "" {
		_ = w.WriteField("caption", truncate(caption, 1000))
	}
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	part, err := w.CreateFormFile("document", filepath.Base(path))
	if err != nil {
		return err
	}
	if _, err := io.Copy(part, f); err != nil {
		return err
	}
	if err := w.Close(); err != nil {
		return err
	}
	resp, err := t.client.Post(t.api("sendDocument"), w.FormDataContentType(), &buf)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
	if resp.StatusCode != 200 {
		return fmt.Errorf("telegram %d: %s", resp.StatusCode, b)
	}
	return nil
}

func truncate(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n]) + "…"
}
