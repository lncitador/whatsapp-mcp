package wa

import (
	"strings"
	"testing"
	"time"

	"go.mau.fi/whatsmeow"
	"go.mau.fi/whatsmeow/proto/waE2E"
	"go.mau.fi/whatsmeow/types"
	"go.mau.fi/whatsmeow/types/events"

	"github.com/lncitador/whatsapp-mcp/internal/store"
	"github.com/lncitador/whatsapp-mcp/internal/stream"
)

func replyTo(id string, quoted *waE2E.Message) *waE2E.ContextInfo {
	return &waE2E.ContextInfo{
		StanzaID:      ptr(id),
		Participant:   ptr("5511888888888@s.whatsapp.net"),
		QuotedMessage: quoted,
	}
}

func TestDescribeQuote(t *testing.T) {
	c, _ := testClient(t)
	text := &waE2E.Message{Conversation: ptr("bom  dia\ntudo bem?")}
	textQuote := store.Quote{QuotedMessageID: "Q1", QuotedSender: "5511888888888", QuotedText: "bom dia tudo bem?"}
	image := &waE2E.Message{ImageMessage: &waE2E.ImageMessage{}}
	ext := func(ci *waE2E.ContextInfo) *waE2E.Message {
		return &waE2E.Message{ExtendedTextMessage: &waE2E.ExtendedTextMessage{Text: ptr("sim"), ContextInfo: ci}}
	}

	cases := []struct {
		name string
		msg  *waE2E.Message
		want store.Quote
	}{
		{"text", ext(replyTo("Q1", text)), textQuote},
		{"image", &waE2E.Message{ImageMessage: &waE2E.ImageMessage{ContextInfo: replyTo("Q1", text)}}, textQuote},
		{"video", &waE2E.Message{VideoMessage: &waE2E.VideoMessage{ContextInfo: replyTo("Q1", text)}}, textQuote},
		{"video note", &waE2E.Message{PtvMessage: &waE2E.VideoMessage{ContextInfo: replyTo("Q1", text)}}, textQuote},
		{"audio", &waE2E.Message{AudioMessage: &waE2E.AudioMessage{ContextInfo: replyTo("Q1", text)}}, textQuote},
		{"document", &waE2E.Message{DocumentMessage: &waE2E.DocumentMessage{ContextInfo: replyTo("Q1", text)}}, textQuote},
		{"sticker", &waE2E.Message{StickerMessage: &waE2E.StickerMessage{ContextInfo: replyTo("Q1", text)}}, textQuote},
		{"location", &waE2E.Message{LocationMessage: &waE2E.LocationMessage{ContextInfo: replyTo("Q1", text)}}, textQuote},
		{
			"quoting an image without caption", ext(replyTo("Q1", image)),
			store.Quote{QuotedMessageID: "Q1", QuotedSender: "5511888888888", QuotedMediaType: "image"},
		},
		{
			"quoting a wrapped image",
			ext(replyTo("Q1", &waE2E.Message{EphemeralMessage: &waE2E.FutureProofMessage{Message: image}})),
			store.Quote{QuotedMessageID: "Q1", QuotedSender: "5511888888888", QuotedMediaType: "image"},
		},
		{
			"long text is cut on a rune boundary",
			ext(replyTo("Q1", &waE2E.Message{Conversation: ptr(strings.Repeat("ç", 500))})),
			store.Quote{QuotedMessageID: "Q1", QuotedSender: "5511888888888", QuotedText: strings.Repeat("ç", 200) + "…"},
		},
		{"id only", ext(&waE2E.ContextInfo{StanzaID: ptr("Q1")}), store.Quote{QuotedMessageID: "Q1"}},
		{"plain text", text, store.Quote{}},
		{"mention is not a reply", ext(&waE2E.ContextInfo{MentionedJID: []string{"5511888888888@s.whatsapp.net"}}), store.Quote{}},
		{"nil", nil, store.Quote{}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := c.describeQuote(tc.msg); got != tc.want {
				t.Fatalf("got %+v, want %+v", got, tc.want)
			}
		})
	}
}

// The case that motivated the feature: a text answering a photo that has no
// caption. All three paths must both persist and publish the quote.
func TestReplyToImageIsStoredAndPublished(t *testing.T) {
	chat := types.JID{User: "5511888888888", Server: types.DefaultUserServer}
	ts := time.Date(2026, 7, 31, 18, 0, 0, 0, time.UTC)
	msg := &waE2E.Message{ExtendedTextMessage: &waE2E.ExtendedTextMessage{
		Text:        ptr("esse aqui"),
		ContextInfo: replyTo("IMG1", &waE2E.Message{ImageMessage: &waE2E.ImageMessage{}}),
	}}
	want := store.Quote{QuotedMessageID: "IMG1", QuotedSender: "5511888888888", QuotedMediaType: "image"}

	paths := map[string]func(*Client){
		"live": func(c *Client) {
			c.handleMessage(&events.Message{
				Info: types.MessageInfo{
					MessageSource: types.MessageSource{Chat: chat, Sender: chat}, ID: "R1", Timestamp: ts,
				},
				Message: msg,
			})
		},
		"history": func(c *Client) {
			c.handleHistorySync(historySyncEvent(chat.String(), "Fulano",
				webMsg(chat.String(), chat.String(), "R1", ts, msg)))
		},
		"outgoing": func(c *Client) {
			c.storeOutgoing(chat, whatsmeow.SendResponse{ID: "R1", Timestamp: ts}, msg)
		},
	}
	for name, deliver := range paths {
		t.Run(name, func(t *testing.T) {
			c, log := testClient(t)
			sub := stream.Subscribe()
			defer stream.Unsubscribe(sub)
			deliver(c)

			got, err := c.st.GetLastMessageForChat(chat.String())
			if err != nil || got == nil {
				t.Fatalf("message not stored: %v; warns:\n%s", err, log.allWarns())
			}
			if got.Quote != want {
				t.Errorf("stored quote = %+v, want %+v", got.Quote, want)
			}
			select {
			case evt := <-sub.C:
				if evt.Quote != want {
					t.Errorf("published quote = %+v, want %+v", evt.Quote, want)
				}
			case <-time.After(time.Second):
				t.Fatal("no event published")
			}
		})
	}
}
