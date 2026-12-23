package api

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/lncitador/whatsapp-mcp/internal/config"
	"github.com/lncitador/whatsapp-mcp/internal/store"
)

type rpcArgs struct {
	Query              string   `json:"query"`
	After              string   `json:"after"`
	Before             string   `json:"before"`
	SenderPhoneNumber  string   `json:"sender_phone_number"`
	ChatJID            string   `json:"chat_jid"`
	Limit              int      `json:"limit"`
	Page               int      `json:"page"`
	IncludeContext     *bool    `json:"include_context"`
	ContextBefore      int      `json:"context_before"`
	ContextAfter       int      `json:"context_after"`
	IncludeLastMessage *bool    `json:"include_last_message"`
	SortBy             string   `json:"sort_by"`
	JID                string   `json:"jid"`
	MessageID          string   `json:"message_id"`
	Recipient          string   `json:"recipient"`
	Message            string   `json:"message"`
	MediaPath          string   `json:"media_path"`
	ReplyToMessageID   string   `json:"reply_to_message_id"`
	ReplyToSenderJID   string   `json:"reply_to_sender_jid"`
	Name               string   `json:"name"`
	Participants       []string `json:"participants"`
	IsCommunity        bool     `json:"is_community"`
	CommunityParentJID string   `json:"community_parent_jid"`
	ForceReprocess     bool     `json:"force_reprocess"`
}

func (s *Server) handleRPC(w http.ResponseWriter, r *http.Request) {
	tool := r.PathValue("tool")
	var a rpcArgs
	if err := json.NewDecoder(r.Body).Decode(&a); err != nil {
		writeError(w, 400, "invalid JSON body: "+err.Error())
		return
	}

	// Synchronous on purpose: this is the audit trail for sends, and a
	// goroutine racing daemon shutdown loses exactly the entries that matter.
	logToolCall(auditLogPath(), tool, a.Recipient, r.RemoteAddr)

	switch tool {
	case "search_contacts":
		res, err := s.deps.Store.SearchContacts(a.Query)
		respond(w, res, err)
	case "list_messages":
		args := store.ListMessagesArgs{
			SenderPhoneNumber: a.SenderPhoneNumber, ChatJID: a.ChatJID,
			Query: a.Query, Limit: a.Limit, Page: a.Page,
		}
		if args.Limit > 100 {
			args.Limit = 100
		}
		var err error
		if args.After, err = parseISO(a.After); err != nil {
			writeError(w, 400, err.Error())
			return
		}
		if args.Before, err = parseISO(a.Before); err != nil {
			writeError(w, 400, err.Error())
			return
		}
		msgs, err := s.deps.Store.ListMessages(args)
		if err != nil {
			respond(w, nil, err)
			return
		}
		includeCtx := a.IncludeContext == nil || *a.IncludeContext
		if includeCtx {
			cb, ca := a.ContextBefore, a.ContextAfter
			if cb == 0 {
				cb = 1
			}
			if ca == 0 {
				ca = 1
			}
			var expanded []store.Message
			for _, m := range msgs {
				ctx, err := s.deps.Store.GetMessageContext(m.ID, cb, ca)
				if err != nil {
					continue
				}
				expanded = append(expanded, ctx.Before...)
				expanded = append(expanded, ctx.Message)
				expanded = append(expanded, ctx.After...)
			}
			msgs = expanded
		}
		respond(w, s.formatMessages(msgs), nil)
	case "list_chats":
		ilm := a.IncludeLastMessage == nil || *a.IncludeLastMessage
		sortBy := a.SortBy
		if sortBy == "" {
			sortBy = "last_active"
		}
		res, err := s.deps.Store.ListChats(a.Query, a.Limit, a.Page, ilm, sortBy)
		respond(w, res, err)
	case "get_chat":
		ilm := a.IncludeLastMessage == nil || *a.IncludeLastMessage
		res, err := s.deps.Store.GetChat(a.ChatJID, ilm)
		respond(w, res, err)
	case "get_direct_chat_by_contact":
		res, err := s.deps.Store.GetDirectChatByContact(a.SenderPhoneNumber)
		respond(w, res, err)
	case "get_contact_chats":
		res, err := s.deps.Store.GetContactChats(a.JID, a.Limit, a.Page)
		respond(w, res, err)
	case "get_last_interaction":
		m, err := s.deps.Store.GetLastInteraction(a.JID)
		if err != nil || m == nil {
			respond(w, "", err)
			return
		}
		respond(w, s.formatMessage(*m), nil)
	case "get_message_context":
		cb, ca := a.ContextBefore, a.ContextAfter
		if cb == 0 {
			cb = 5
		}
		if ca == 0 {
			ca = 5
		}
		res, err := s.deps.Store.GetMessageContext(a.MessageID, cb, ca)
		respond(w, res, err)
	case "send_message":
		if a.Recipient == "" {
			writeError(w, 400, "recipient must be provided")
			return
		}
		reqID := s.approvals.Create("send_message", a.Recipient, a.Message, "")
		res := pendingApproval(reqID)
		res["reply_to_message_id"] = a.ReplyToMessageID
		res["reply_to_sender_jid"] = a.ReplyToSenderJID
		respond(w, res, nil)
	case "send_file":
		if a.Recipient == "" || a.MediaPath == "" {
			writeError(w, 400, "recipient and media_path must be provided")
			return
		}
		cleanPath, err := validateMediaPath(a.MediaPath, config.BaseDir())
		if err != nil {
			writeError(w, 400, err.Error())
			return
		}
		reqID := s.approvals.Create("send_file", a.Recipient, "", cleanPath)
		respond(w, pendingApproval(reqID), nil)
	case "send_audio_message":
		if a.Recipient == "" || a.MediaPath == "" {
			writeError(w, 400, "recipient and media_path must be provided")
			return
		}
		cleanPath, err := validateMediaPath(a.MediaPath, config.BaseDir())
		if err != nil {
			writeError(w, 400, err.Error())
			return
		}
		reqID := s.approvals.Create("send_audio_message", a.Recipient, "", cleanPath)
		respond(w, pendingApproval(reqID), nil)
	case "download_media":
		path, mediaType, filename, err := s.deps.WA.DownloadMedia(a.MessageID, a.ChatJID)
		if err != nil {
			respond(w, nil, err)
			return
		}
		respond(w, map[string]any{"path": path, "media_type": mediaType, "filename": filename}, nil)
	case "create_group":
		if a.Name == "" {
			writeError(w, 400, "name is required")
			return
		}
		if len(a.Participants) == 0 {
			writeError(w, 400, "at least one participant is required")
			return
		}
		groupJID, err := s.deps.WA.CreateGroup(a.Name, a.Participants, a.IsCommunity, a.CommunityParentJID)
		if err != nil {
			respond(w, nil, err)
			return
		}
		respond(w, map[string]any{"success": true, "group_jid": groupJID}, nil)
	case "leave_group":
		if a.JID == "" {
			writeError(w, 400, "jid is required")
			return
		}
		if err := s.deps.WA.LeaveGroup(a.JID); err != nil {
			respond(w, nil, err)
			return
		}
		respond(w, map[string]any{"success": true}, nil)
	case "transcribe_media":
		if a.MessageID == "" || a.ChatJID == "" {
			writeError(w, 400, "message_id and chat_jid are required")
			return
		}
		res, err := s.deps.WA.TranscribeMedia(a.MessageID, a.ChatJID, a.ForceReprocess)
		respond(w, res, err)
	default:
		writeError(w, 404, "unknown tool: "+tool)
	}
}

func pendingApproval(reqID string) map[string]any {
	return map[string]any{
		"success":    false,
		"status":     "pending_approval",
		"request_id": reqID,
		"message": "Send requires approval. Confirm with the user, then call the " +
			"approve_send tool with this request_id (or reject_send to cancel). " +
			"Without MCP: POST " + config.BaseURL() + "/api/approve/" + reqID + ".",
	}
}

func respond(w http.ResponseWriter, v any, err error) {
	if err != nil {
		writeError(w, 500, err.Error())
		return
	}
	writeResult(w, v)
}

func parseISO(s string) (time.Time, error) {
	if s == "" {
		return time.Time{}, nil
	}
	for _, l := range []string{time.RFC3339, "2006-01-02T15:04:05", "2006-01-02"} {
		if t, err := time.Parse(l, s); err == nil {
			return t, nil
		}
	}
	return time.Time{}, &time.ParseError{Layout: time.RFC3339, Value: s,
		Message: ": invalid date, use ISO-8601 (e.g. 2026-07-08T00:00:00Z)"}
}

func (s *Server) formatMessage(m store.Message) string {
	out := "[" + m.Timestamp.Format("2006-01-02 15:04:05") + "] "
	if m.ChatName != "" {
		out = "[" + m.Timestamp.Format("2006-01-02 15:04:05") + "] Chat: " + m.ChatName + " "
	}
	prefix := ""
	if m.MediaType != "" {
		prefix = "[" + m.MediaType + " - Message ID: " + m.ID + " - Chat JID: " + m.ChatJID + "] "
	}
	sender := "Me"
	if !m.IsFromMe {
		if m.SenderName != "" {
			sender = m.SenderName
		} else {
			sender = s.deps.Store.SenderName(m.Sender)
		}
	}
	return out + "From: " + sender + ": " + s.formatQuote(m.Quote) + prefix + sanitizeContent(m.Content) + "\n"
}

// formatQuote renders the message a reply points at, or "" for a non-reply.
func (s *Server) formatQuote(q store.Quote) string {
	if q.QuotedMessageID == "" {
		return ""
	}
	out := "[reply to "
	if q.QuotedSender != "" {
		out += s.deps.Store.SenderName(q.QuotedSender) + " - "
	}
	out += "Message ID: " + q.QuotedMessageID
	if q.QuotedMediaType != "" {
		out += " - " + q.QuotedMediaType
	}
	if q.QuotedText != "" {
		out += fmt.Sprintf(" - %q", sanitizeContent(q.QuotedText))
	}
	return out + "] "
}

func (s *Server) enrichMessages(msgs []store.Message) []store.Message {
	for i := range msgs {
		if !msgs[i].IsFromMe && msgs[i].SenderName == "" {
			msgs[i].SenderName = s.deps.Store.SenderName(msgs[i].Sender)
		}
	}
	return msgs
}

func (s *Server) enrichChat(c store.Chat) store.Chat {
	if c.LastSender != "" && !c.LastIsFromMe && c.LastSenderName == "" {
		c.LastSenderName = s.deps.Store.SenderName(c.LastSender)
	}
	return c
}

func (s *Server) enrichChats(chats []store.Chat) []store.Chat {
	for i := range chats {
		chats[i] = s.enrichChat(chats[i])
	}
	return chats
}

func (s *Server) formatMessages(msgs []store.Message) string {
	if len(msgs) == 0 {
		return "No messages to display."
	}
	var b strings.Builder
	for _, m := range msgs {
		b.WriteString(s.formatMessage(m))
	}
	return b.String()
}
