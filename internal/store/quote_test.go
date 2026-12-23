package store

import (
	"database/sql"
	"path/filepath"
	"testing"
	"time"

	"github.com/lncitador/whatsapp-mcp/internal/config"
)

// A database written before replies were tracked must open without losing
// anything, and its messages must read as "not a reply".
func TestOpenUpgradesDatabaseWithoutQuoteColumns(t *testing.T) {
	t.Setenv("WHATSAPP_MCP_DIR", t.TempDir())
	if err := config.EnsureDirs(); err != nil {
		t.Fatal(err)
	}
	old, err := sql.Open("sqlite", filepath.Join(config.StoreDir(), "messages.db"))
	if err != nil {
		t.Fatal(err)
	}
	const chat = "5511999999999@s.whatsapp.net"
	const rows = 20000
	if _, err := old.Exec(`
		CREATE TABLE chats (jid TEXT PRIMARY KEY, name TEXT, last_message_time TIMESTAMP);
		CREATE TABLE messages (
			id TEXT, chat_jid TEXT, sender TEXT, content TEXT, timestamp TIMESTAMP,
			is_from_me BOOLEAN, media_type TEXT, filename TEXT, url TEXT, media_key BLOB,
			file_sha256 BLOB, file_enc_sha256 BLOB, file_length INTEGER,
			PRIMARY KEY (id, chat_jid), FOREIGN KEY (chat_jid) REFERENCES chats(jid)
		);
		INSERT INTO chats VALUES ('5511999999999@s.whatsapp.net', 'Alice', '2026-07-08 12:00:00+00:00');
		WITH RECURSIVE n(i) AS (SELECT 1 UNION ALL SELECT i+1 FROM n WHERE i < 20000)
		INSERT INTO messages SELECT 'OLD'||i, '5511999999999@s.whatsapp.net', '5511999999999', 'antiga '||i,
			'2026-07-08 12:00:00+00:00', 0, '', '', '', NULL, NULL, NULL, 0 FROM n;
	`); err != nil {
		t.Fatal(err)
	}
	if err := old.Close(); err != nil {
		t.Fatal(err)
	}

	// Twice: the second Open must find the columns and change nothing.
	for i := 0; i < 2; i++ {
		s, err := Open()
		if err != nil {
			t.Fatalf("open #%d: %v", i+1, err)
		}
		if n, err := s.CountMessages(); err != nil || n != int64(rows+i) {
			t.Fatalf("open #%d: %d messages (%v), want %d", i+1, n, err, rows+i)
		}
		mc, err := s.GetMessageContext("OLD7", 0, 0)
		if err != nil {
			t.Fatal(err)
		}
		if mc.Message.Content != "antiga 7" || mc.Message.Quote != (Quote{}) {
			t.Fatalf("old message = %+v", mc.Message)
		}
		want := Quote{QuotedMessageID: "OLD7", QuotedSender: "5511999999999", QuotedText: "antiga 7", QuotedMediaType: "image"}
		if err := s.StoreMessage(NewMessage{ID: "NEW", ChatJID: chat, Sender: "5511999999999",
			Content: "resposta", Timestamp: time.Now(), Quote: want}); err != nil {
			t.Fatal(err)
		}
		msgs, err := s.ListMessages(ListMessagesArgs{Query: "resposta"})
		if err != nil || len(msgs) != 1 || msgs[0].Quote != want {
			t.Fatalf("reply round trip = %+v (%v)", msgs, err)
		}
		if err := s.Close(); err != nil {
			t.Fatal(err)
		}
	}
}
