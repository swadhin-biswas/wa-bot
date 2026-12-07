package main

import (
	"encoding/json"
	"fmt"
	"html"
	"os"
	"path/filepath"
	"strings"
)

// ExportChat writes one chat as a self-contained HTML page or JSON array.
// Media links are relative to the output file so the export stays portable.
func ExportChat(a *Archive, chat, format, out string) error {
	msgs, err := a.MessagesByChat(chat, 1_000_000)
	if err != nil {
		return err
	}
	switch format {
	case "json":
		b, err := json.MarshalIndent(msgs, "", "  ")
		if err != nil {
			return err
		}
		return os.WriteFile(out, b, 0o600)
	case "html", "":
		var sb strings.Builder
		sb.WriteString("<!doctype html><meta charset=\"utf-8\">")
		sb.WriteString("<title>" + html.EscapeString(chat) + "</title>")
		sb.WriteString(`<style>
body{font-family:system-ui,sans-serif;max-width:820px;margin:2rem auto;padding:0 1rem;background:#111;color:#eee}
.msg{margin:.6rem 0;padding:.6rem .8rem;border-radius:.6rem;background:#1d1d1f}
.me{background:#123b2a}
.meta{font-size:.75rem;color:#9aa}
a{color:#6cf}
</style>`)
		for _, m := range msgs {
			who := m.SenderJID
			cls := "msg"
			if m.FromMe {
				who, cls = "me", "msg me"
			}
			text := html.EscapeString(firstNonEmpty(m.Text, m.Caption))
			media := ""
			if m.MediaPath != "" {
				rel, err := filepath.Rel(filepath.Dir(out), m.MediaPath)
				if err != nil {
					rel = m.MediaPath
				}
				media = fmt.Sprintf(` <a href="%s">[%s]</a>`,
					html.EscapeString(rel), html.EscapeString(m.Type))
			}
			fmt.Fprintf(&sb, `<div class="%s"><div class="meta">%s · %s</div><div>%s%s</div></div>`+"\n",
				cls, m.TS.Format("2006-01-02 15:04"), html.EscapeString(who), text, media)
		}
		return os.WriteFile(out, []byte(sb.String()), 0o600)
	default:
		return fmt.Errorf("unknown format %q (use html or json)", format)
	}
}
