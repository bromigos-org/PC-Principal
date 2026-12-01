package run

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/bromigos-org/pc-principal/internal/commands"
	"github.com/bromigos-org/pc-principal/internal/memory"
	"github.com/bromigos-org/pc-principal/internal/vent"
	"github.com/bwmarrin/discordgo"
)

// What a vent post must never take to memory: its author, its text, its
// thread, its messages and anything linked or attached in it.
var ventSecrets = []string{"member-9", "vent-author", "a hard week", "I can't sleep", "post-member", "post-bot", "vent-msg-1", "secret-link.example", "attachment-1", "cdn.example/vent.png"}

// ventSession is runSession with the vent forum, one post a member just made,
// and one post the bot already made anonymous, all in the state as the
// gateway would have put them there. Discord answers through the recorder.
func ventSession(t *testing.T) (*discordgo.Session, *ventRecorder) {
	t.Helper()
	s := runSession(t)
	for _, channel := range []*discordgo.Channel{
		{ID: "forum-1", GuildID: "guild-1", Name: vent.ForumName, Type: discordgo.ChannelTypeGuildForum},
		{ID: "post-member", GuildID: "guild-1", Name: "a hard week", ParentID: "forum-1", OwnerID: "member-9", Type: discordgo.ChannelTypeGuildPublicThread},
		{ID: "post-bot", GuildID: "guild-1", Name: "a hard week", ParentID: "forum-1", OwnerID: "bot-1", Type: discordgo.ChannelTypeGuildPublicThread},
	} {
		if err := s.State.ChannelAdd(channel); err != nil {
			t.Fatalf("add %s to state: %v", channel.ID, err)
		}
	}
	recorder := &ventRecorder{}
	s.Client = recorder.client(t)
	return s, recorder
}

type ventCall struct {
	method string
	path   string
	body   map[string]any
}

type ventRecorder struct {
	calls []ventCall
}

func (r *ventRecorder) client(t *testing.T) *http.Client {
	t.Helper()
	return &http.Client{Transport: runRoundTripFunc(func(req *http.Request) (*http.Response, error) {
		call := ventCall{method: req.Method, path: strings.TrimPrefix(req.URL.Path, "/api/v9")}
		if req.Body != nil {
			raw, _ := io.ReadAll(req.Body)
			_ = json.Unmarshal(raw, &call.body)
		}
		r.calls = append(r.calls, call)
		body := `{}`
		switch {
		case req.Method == http.MethodPost && strings.HasSuffix(call.path, "/threads"):
			body = `{"id":"post-new","parent_id":"forum-1","owner_id":"bot-1","type":11}`
		case req.Method == http.MethodPost && strings.HasSuffix(call.path, "/messages"):
			body = `{"id":"sent-1","channel_id":"post-bot","content":"ok"}`
		case req.Method == http.MethodDelete && strings.HasPrefix(call.path, "/channels/") && !strings.Contains(call.path, "/messages/"):
			body = `{"id":"post-member","type":11}`
		case req.Method == http.MethodDelete:
			return &http.Response{StatusCode: http.StatusNoContent, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(""))}, nil
		}
		return &http.Response{StatusCode: http.StatusOK, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(body))}, nil
	})}
}

func (r *ventRecorder) find(method, path string) *ventCall {
	for i := range r.calls {
		if r.calls[i].method == method && r.calls[i].path == path {
			return &r.calls[i]
		}
	}
	return nil
}

// conversationSpy is the conversation's memory. It counts every call the
// conversation makes, so a test can show the conversation never ran.
type conversationSpy struct {
	fakeLiveMemoryClient
	calls []string
}

func (c *conversationSpy) AddMessage(ctx context.Context, message memory.Message) error {
	c.calls = append(c.calls, "add message: "+message.Content)
	return nil
}

func (c *conversationSpy) GetMemoryContext(ctx context.Context, request memory.MemoryContextRequest) (memory.MemoryContextResponse, error) {
	c.calls = append(c.calls, "memory context: "+request.Query)
	return memory.MemoryContextResponse{}, nil
}

func (c *conversationSpy) StartReasoningTrace(ctx context.Context, request memory.ReasoningTraceStartRequest) (memory.ReasoningTraceStartResponse, error) {
	c.calls = append(c.calls, "reasoning trace")
	return memory.ReasoningTraceStartResponse{}, nil
}

func captureMemory(t *testing.T) (*fakeLiveMemoryClient, *conversationSpy) {
	t.Helper()
	events := &fakeLiveMemoryClient{}
	configureLiveMessageIngestion(events, "tenant-1")
	spy := &conversationSpy{}
	commands.ConfigureMemory(spy)
	t.Cleanup(func() {
		configureLiveMessageIngestion(memory.NewClient(memory.Config{}, nil), "bromigos")
		commands.ConfigureMemory(nil)
	})
	return events, spy
}

func assertNothingReachedMemory(t *testing.T, events *fakeLiveMemoryClient, spy *conversationSpy) {
	t.Helper()
	if len(events.events) != 0 {
		raw, _ := json.Marshal(events.events)
		t.Fatalf("expected no memory events from the vent forum, got %d: %s", len(events.events), raw)
	}
	if len(spy.calls) != 0 {
		t.Fatalf("expected the conversation not to run in the vent forum, got %v", spy.calls)
	}
}

func ventMessage(channelID string, content string) *discordgo.MessageCreate {
	return &discordgo.MessageCreate{Message: &discordgo.Message{
		ID:        "vent-msg-1",
		ChannelID: channelID,
		GuildID:   "guild-1",
		Content:   content,
		Author:    &discordgo.User{ID: "member-9", Username: "vent-author"},
		Member:    &discordgo.Member{Roles: nil},
		Mentions:  []*discordgo.User{{ID: "bot-1", Username: "PC Principal", Bot: true}},
		Attachments: []*discordgo.MessageAttachment{{
			ID: "attachment-1", Filename: "vent.png", URL: "https://cdn.example/vent.png", ContentType: "image/png", Size: 10,
		}},
	}}
}

func TestVent_new_post_is_reposted_by_the_bot_and_never_recorded(t *testing.T) {
	// Given
	events, spy := captureMemory(t)
	s, recorder := ventSession(t)
	message := ventMessage("post-member", "<@bot-1> I can't sleep, see https://secret-link.example/x @everyone")

	// When
	liveMessageHandler(s, message)

	// Then
	assertNothingReachedMemory(t, events, spy)
	if recorder.find(http.MethodDelete, "/channels/post-member") == nil {
		t.Fatalf("expected the member's post to be deleted, got %#v", recorder.calls)
	}
	started := recorder.find(http.MethodPost, "/channels/forum-1/threads")
	if started == nil {
		t.Fatalf("expected the bot to start the post again, got %#v", recorder.calls)
	}
	if started.body["name"] != "a hard week" {
		t.Fatalf("expected the post's title to be kept, got %#v", started.body)
	}
	first, _ := started.body["message"].(map[string]any)
	if first == nil || !strings.Contains(first["content"].(string), "I can't sleep") {
		t.Fatalf("expected the post's text in the bot's post, got %#v", started.body)
	}
	assertPingsNobody(t, first)
}

// After a restart the bot has no memory of the posts it made anonymous. The
// forum says which they are: the bot owns them. ventSession starts from
// nothing but the forum's own state, as a fresh process does.
func TestVent_reply_after_a_restart_is_still_reposted_anonymously(t *testing.T) {
	// Given
	events, spy := captureMemory(t)
	s, recorder := ventSession(t)
	message := ventMessage("post-bot", "I can't sleep either @everyone")

	// When
	liveMessageHandler(s, message)

	// Then
	assertNothingReachedMemory(t, events, spy)
	if recorder.find(http.MethodDelete, "/channels/post-bot/messages/vent-msg-1") == nil {
		t.Fatalf("expected the member's reply to be deleted, got %#v", recorder.calls)
	}
	reposted := recorder.find(http.MethodPost, "/channels/post-bot/messages")
	if reposted == nil || reposted.body["content"] != "Anonymous: I can't sleep either @everyone" {
		t.Fatalf("expected the reply posted again as Anonymous, got %#v", recorder.calls)
	}
	assertPingsNobody(t, reposted.body)
	if recorder.find(http.MethodDelete, "/channels/post-bot") != nil {
		t.Fatal("the bot's own anonymous post must never be deleted")
	}
}

func TestVent_reply_in_a_post_whose_owner_is_unknown_is_reposted_and_the_post_kept(t *testing.T) {
	// Given
	events, spy := captureMemory(t)
	s, recorder := ventSession(t)
	if err := s.State.ChannelAdd(&discordgo.Channel{ID: "post-unknown", GuildID: "guild-1", ParentID: "forum-1", Type: discordgo.ChannelTypeGuildPublicThread}); err != nil {
		t.Fatalf("add post: %v", err)
	}

	// When
	liveMessageHandler(s, ventMessage("post-unknown", "still here"))

	// Then
	assertNothingReachedMemory(t, events, spy)
	if recorder.find(http.MethodDelete, "/channels/post-unknown") != nil {
		t.Fatal("a post whose owner is unknown must not be deleted")
	}
	if recorder.find(http.MethodPost, "/channels/post-unknown/messages") == nil {
		t.Fatalf("expected the reply to be posted again anonymously, got %#v", recorder.calls)
	}
}

func TestVent_message_in_a_channel_that_cannot_be_looked_up_is_not_recorded_or_answered(t *testing.T) {
	// Given
	events, spy := captureMemory(t)
	s := runSession(t) // knows guild-1/channel-1 only, and every Discord call fails

	// When
	liveMessageHandler(s, ventMessage("thread-nobody-knows", "<@bot-1> hello"))

	// Then
	assertNothingReachedMemory(t, events, spy)
}

func TestVent_reactions_in_a_post_are_not_recorded(t *testing.T) {
	// Given
	events, _ := captureMemory(t)
	s, _ := ventSession(t)
	reaction := &discordgo.MessageReaction{UserID: "member-9", MessageID: "vent-msg-1", ChannelID: "post-bot", GuildID: "guild-1", Emoji: discordgo.Emoji{Name: "heart"}}

	// When
	liveReactionAddHandler(s, &discordgo.MessageReactionAdd{MessageReaction: reaction})
	liveReactionRemoveHandler(s, &discordgo.MessageReactionRemove{MessageReaction: reaction})

	// Then
	if len(events.events) != 0 {
		t.Fatalf("expected no reaction events from the vent forum, got %#v", events.events)
	}
}

func TestVent_posts_are_left_out_of_thread_events(t *testing.T) {
	// Given
	events, _ := captureMemory(t)
	s, _ := ventSession(t)
	post, _ := s.State.Channel("post-member")

	// When
	liveThreadCreateHandler(s, &discordgo.ThreadCreate{Channel: post})
	liveThreadUpdateHandler(s, &discordgo.ThreadUpdate{Channel: post, BeforeUpdate: post})
	liveThreadDeleteHandler(s, &discordgo.ThreadDelete{Channel: &discordgo.Channel{ID: "post-member", GuildID: "guild-1", ParentID: "forum-1", Type: discordgo.ChannelTypeGuildPublicThread}})

	// Then
	if len(events.events) != 0 {
		t.Fatalf("expected no thread events for vent posts, got %#v", events.events)
	}
}

func TestVent_messages_elsewhere_are_still_recorded(t *testing.T) {
	// Given
	events, _ := captureMemory(t)
	s, _ := ventSession(t)
	message := ventMessage("channel-1", "a normal day")
	message.Mentions = nil
	message.Attachments = nil

	// When
	liveMessageHandler(s, message)

	// Then
	if len(events.events) == 0 || events.events[0].EventType != memory.EventTypeMessageCreated {
		t.Fatalf("expected a message outside the vent forum to be recorded, got %#v", events.events)
	}
}

func TestVent_startup_snapshot_leaves_out_the_forums_posts(t *testing.T) {
	// Given
	events, _ := captureMemory(t)
	s := runSession(t)
	s.Client = &http.Client{Transport: runRoundTripFunc(func(req *http.Request) (*http.Response, error) {
		body := "[]"
		switch strings.TrimPrefix(req.URL.Path, "/api/v9") {
		case "/guilds/guild-1/channels":
			body = encodeJSON(t, []*discordgo.Channel{
				{ID: "channel-1", Name: "general", Type: discordgo.ChannelTypeGuildText},
				{ID: "forum-1", Name: vent.ForumName, Type: discordgo.ChannelTypeGuildForum},
			})
		case "/guilds/guild-1/threads/active":
			body = encodeJSON(t, discordgo.ThreadsList{Threads: []*discordgo.Channel{
				{ID: "post-member", Name: "a hard week", ParentID: "forum-1", OwnerID: "member-9", Type: discordgo.ChannelTypeGuildPublicThread},
				{ID: "post-bot", Name: "a hard week", ParentID: "forum-1", OwnerID: "bot-1", Type: discordgo.ChannelTypeGuildPublicThread},
				{ID: "thread-public", Name: "builds", ParentID: "channel-1", Type: discordgo.ChannelTypeGuildPublicThread},
			}})
		}
		return &http.Response{StatusCode: http.StatusOK, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(body))}, nil
	})}

	// When
	ingestStartupSnapshot(s, &discordgo.Ready{Guilds: []*discordgo.Guild{{ID: "guild-1"}}})

	// Then
	assertNoVentSecrets(t, events.events)
	if !hasSubject(events.events, "thread-public") {
		t.Fatalf("expected other threads to stay in the snapshot, got %#v", events.events)
	}
	if !hasSubject(events.events, "forum-1") {
		t.Fatalf("expected the forum itself to stay in the snapshot, got %#v", events.events)
	}
}

func hasSubject(events []memory.ClientEvent, subjectID string) bool {
	for _, event := range events {
		if event.Subject.ID == subjectID {
			return true
		}
	}
	return false
}

func assertNoVentSecrets(t *testing.T, events []memory.ClientEvent) {
	t.Helper()
	raw, err := json.Marshal(events)
	if err != nil {
		t.Fatalf("encode events: %v", err)
	}
	for _, secret := range ventSecrets {
		if strings.Contains(string(raw), secret) {
			t.Fatalf("a vent post reached memory: %q found in %s", secret, raw)
		}
	}
}

func assertPingsNobody(t *testing.T, message map[string]any) {
	t.Helper()
	allowed, ok := message["allowed_mentions"].(map[string]any)
	if !ok {
		t.Fatalf("expected allowed_mentions on a vent repost, got %#v", message)
	}
	if parse, _ := allowed["parse"].([]any); len(parse) != 0 {
		t.Fatalf("expected a vent repost to ping nobody, got %#v", allowed)
	}
}
