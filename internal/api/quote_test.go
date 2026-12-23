package api

import (
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/lncitador/whatsapp-mcp/internal/store"
	"github.com/lncitador/whatsapp-mcp/internal/stream"
)

func readData(t *testing.T, br interface{ ReadString(byte) (string, error) }) string {
	t.Helper()
	for {
		line, err := br.ReadString('\n')
		if err != nil {
			t.Fatal(err)
		}
		if data, ok := strings.CutPrefix(strings.TrimSpace(line), "data: "); ok {
			return data
		}
	}
}

// Existing consumers parse this JSON: a non-reply must stay byte-identical to
// what was emitted before quotes existed.
func TestEventsQuoteFields(t *testing.T) {
	ts, _, _ := newTestServer(t)
	br, cancel := openEventStream(t, ts.URL, "")
	defer cancel()
	waitForSubscribers(t, 1)

	at := time.Date(2026, 7, 31, 23, 12, 3, 0, time.UTC)
	const chat = "5511999999999@s.whatsapp.net"
	stream.PublishMessage("M1", chat, "Alice", "5511999999999", false, at, "oi", "", "", store.Quote{})
	stream.PublishMessage("M2", chat, "Alice", "5511999999999", false, at, "oi", "", "", store.Quote{
		QuotedMessageID: "IMG1", QuotedSender: "5511888888888", QuotedText: "le\u200bgenda", QuotedMediaType: "image"})

	const head = `","chat_jid":"5511999999999@s.whatsapp.net","chat_name":"Alice","sender":"5511999999999","sender_name":"Alice","is_from_me":false,"timestamp":"2026-07-31T23:12:03Z","text":"oi","media_type":"","filename":""`
	if got, want := readData(t, br), `{"id":"M1`+head+`}`; got != want {
		t.Errorf("non-reply changed:\n got %s\nwant %s", got, want)
	}
	if got, want := readData(t, br), `{"id":"M2`+head+`,"quoted_message_id":"IMG1","quoted_sender":"5511888888888","quoted_text":"legenda","quoted_media_type":"image"}`; got != want {
		t.Errorf("reply:\n got %s\nwant %s", got, want)
	}
}

func TestToolsShowQuote(t *testing.T) {
	ts, _, st := newTestServer(t)
	const chat = "5511999999999@s.whatsapp.net"
	at := time.Date(2026, 7, 31, 12, 0, 0, 0, time.UTC)
	st.StoreChat(chat, "Alice", at)
	for i, m := range []store.NewMessage{
		{ID: "M1", Content: "comum"},
		{ID: "M2", Content: "resposta a texto", Quote: store.Quote{QuotedMessageID: "M1", QuotedSender: "5511999999999", QuotedText: "comum"}},
		{ID: "M3", Content: "resposta a imagem", Quote: store.Quote{QuotedMessageID: "IMG1", QuotedSender: "5511999999999", QuotedMediaType: "image"}},
		{ID: "M4", Content: "sem remetente", Quote: store.Quote{QuotedMessageID: "M1"}},
	} {
		m.ChatJID, m.Sender, m.Timestamp = chat, "5511999999999", at.Add(time.Duration(i)*time.Minute)
		if err := st.StoreMessage(m); err != nil {
			t.Fatal(err)
		}
	}
	call := func(tool, body string) string {
		resp, err := http.Post(ts.URL+"/api/rpc/"+tool, "application/json", strings.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		b, _ := io.ReadAll(resp.Body)
		return string(b)
	}

	var list struct{ Result string }
	if err := json.Unmarshal([]byte(call("list_messages", `{"include_context":false}`)), &list); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		"From: Alice: comum\n",
		`From: Alice: [reply to Alice - Message ID: M1 - "comum"] resposta a texto`,
		`From: Alice: [reply to Alice - Message ID: IMG1 - image] resposta a imagem`,
		`From: Alice: [reply to Message ID: M1] sem remetente`,
	} {
		if !strings.Contains(list.Result, want) {
			t.Errorf("list_messages lacks %q:\n%s", want, list.Result)
		}
	}

	if got := call("get_message_context", `{"message_id":"M3"}`); !strings.Contains(got, `"quoted_message_id":"IMG1","quoted_sender":"5511999999999","quoted_media_type":"image"`) {
		t.Errorf("get_message_context lacks the quote: %s", got)
	}
}
