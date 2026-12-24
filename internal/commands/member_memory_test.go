package commands

import (
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/bromigos-org/pc-principal/internal/memory"
	"github.com/bwmarrin/discordgo"
)

// memberMemoryDiscord records what the bot sends: to the DM channel it opens
// with a member, and to the channel the command was written in.
type memberMemoryDiscord struct {
	dmOpenedFor []string
	dm          []discordgo.MessageSend
	inChannel   []discordgo.MessageSend
	dmRefused   bool
}

func (d *memberMemoryDiscord) client(t *testing.T) *http.Client {
	t.Helper()
	return &http.Client{Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
		path := strings.TrimPrefix(req.URL.Path, "/api/v9")
		respond := func(status int, body string) (*http.Response, error) {
			return &http.Response{StatusCode: status, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(body))}, nil
		}
		decode := func() discordgo.MessageSend {
			var sent discordgo.MessageSend
			if err := json.NewDecoder(req.Body).Decode(&sent); err != nil {
				t.Fatalf("decode message send: %v", err)
			}
			return sent
		}
		switch {
		case req.Method == http.MethodPost && path == "/users/@me/channels":
			var body struct {
				RecipientID string `json:"recipient_id"`
			}
			_ = json.NewDecoder(req.Body).Decode(&body)
			d.dmOpenedFor = append(d.dmOpenedFor, body.RecipientID)
			if d.dmRefused {
				return respond(http.StatusForbidden, `{"message":"Cannot send messages to this user","code":50007}`)
			}
			return respond(http.StatusOK, `{"id":"dm-1","type":1}`)
		case req.Method == http.MethodPost && path == "/channels/dm-1/messages":
			d.dm = append(d.dm, decode())
			return respond(http.StatusOK, `{"id":"sent-dm","channel_id":"dm-1"}`)
		case req.Method == http.MethodPost && path == "/channels/channel-1/messages":
			d.inChannel = append(d.inChannel, decode())
			return respond(http.StatusOK, `{"id":"sent-1","channel_id":"channel-1"}`)
		case req.Method == http.MethodGet && strings.HasSuffix(path, "/emojis"):
			return respond(http.StatusOK, `[]`)
		}
		return respond(http.StatusNotFound, `{"message":"Unknown"}`)
	})}
}

func (d *memberMemoryDiscord) dmText() string {
	var sb strings.Builder
	for _, sent := range d.dm {
		sb.WriteString(sent.Content)
	}
	return sb.String()
}

// The records the stand-in starts with: user-1 in this server, in another
// server, in DMs and with no space; and two other members.
func memberRecords() []standInRecord {
	return []standInRecord{
		{ID: "r1", Content: "user-1 likes rocket league", Kind: "facts", TenantID: "bromigos", UserID: "user-1", SpaceID: "guild-1"},
		{ID: "r2", Content: "user-1 said hi in general", Kind: "messages", TenantID: "bromigos", UserID: "user-1", SpaceID: "guild-1"},
		{ID: "r3", Content: "user-1 plays on another server", Kind: "messages", TenantID: "bromigos", UserID: "user-1", SpaceID: "guild-2"},
		{ID: "r4", Content: "user-1 asked something in a DM", Kind: "messages", TenantID: "bromigos", UserID: "user-1", SpaceID: "dm"},
		{ID: "r5", Content: "user-1 has a birthday in May", Kind: "facts", TenantID: "bromigos", UserID: "user-1"},
		{ID: "r6", Content: "user-2 likes chess", Kind: "facts", TenantID: "bromigos", UserID: "user-2", SpaceID: "guild-1"},
		{ID: "r7", Content: "user-2 said hi", Kind: "messages", TenantID: "bromigos", UserID: "user-2", SpaceID: "dm"},
		{ID: "r8", Content: "user-3 is a moderator", Kind: "facts", TenantID: "bromigos", UserID: "user-3", SpaceID: "guild-1"},
	}
}

// useMemberMemory switches the commands on against a real memory client that
// talks to the stand-in, and puts everything back afterwards.
func useMemberMemory(t *testing.T, standIn *echomancerStandIn, url string, adminToken string) {
	t.Helper()
	previousEnabled, previousRecords, previousTenant := memberMemoryEnabled, memberMemory, conversationMemoryTenantID
	t.Cleanup(func() {
		memberMemoryEnabled, memberMemory, conversationMemoryTenantID = previousEnabled, previousRecords, previousTenant
	})
	client := memory.NewUserRecords(memory.NewClient(memory.Config{Enabled: true, BaseURL: url, Token: standIn.serviceToken, TenantID: "bromigos"}, nil), adminToken)
	ConfigureMemoryTenant("bromigos")
	ConfigureMemberMemory(true, client)
}

func memberCommand(t *testing.T, content string, discord *memberMemoryDiscord) (*discordgo.Session, *discordgo.MessageCreate) {
	t.Helper()
	s, m := mentionSessionAndMessage(t, mentionToken("bot-1")+" "+content)
	s.Client = discord.client(t)
	return s, m
}

func recordIDs(records []standInRecord) string {
	ids := make([]string, 0, len(records))
	for _, record := range records {
		ids = append(ids, record.ID)
	}
	return strings.Join(ids, ",")
}

func TestMemoryCommands_are_off_by_default(t *testing.T) {
	// Given: the switch as the process starts, and a memory service with records
	if memberMemoryEnabled {
		t.Fatal("expected the member memory commands to start switched off")
	}
	standIn, url := newEchomancerStandIn(t, memberRecords()...)
	client := memory.NewUserRecords(memory.NewClient(memory.Config{Enabled: true, BaseURL: url, Token: standIn.serviceToken}, nil), standIn.adminToken)
	previousRecords := memberMemory
	memberMemory = client
	t.Cleanup(func() { memberMemory = previousRecords })
	discord := &memberMemoryDiscord{}

	// When
	sHelp, mHelp := memberCommand(t, "help", discord)
	Help(sHelp, mHelp)
	sMem, mMem := memberCommand(t, "memory", discord)
	names := []string{}
	for _, cmd := range mentionCommands(sMem, mMem) {
		names = append(names, cmd.Name)
	}
	ShowMemory(sMem, mMem)
	sForget, mForget := memberCommand(t, "forget confirm", discord)
	ForgetMemory(sForget, mForget)

	// Then
	help := discord.dmText()
	if strings.Contains(help, "memory") || strings.Contains(help, "forget") {
		t.Fatalf("expected help to leave out the switched-off commands, got %q", help)
	}
	if !strings.Contains(help, "ping") {
		t.Fatalf("expected help to list the other commands, got %q", help)
	}
	for _, name := range names {
		if name == "memory" || name == "forget" {
			t.Fatalf("expected %q not to be run as a command while off, got commands %v", name, names)
		}
	}
	if got := standIn.seen(); len(got) != 0 {
		t.Fatalf("expected no memory service request while off, got %#v", got)
	}
	if got := recordIDs(standIn.remaining()); got != "r1,r2,r3,r4,r5,r6,r7,r8" {
		t.Fatalf("expected every record kept, got %s", got)
	}
}

func TestMemoryCommands_are_listed_and_run_when_switched_on(t *testing.T) {
	// Given
	standIn, url := newEchomancerStandIn(t, memberRecords()...)
	useMemberMemory(t, standIn, url, standIn.adminToken)
	discord := &memberMemoryDiscord{}

	// When
	s, m := memberCommand(t, "help", discord)
	Help(s, m)
	names := map[string]bool{}
	for _, cmd := range mentionCommands(s, m) {
		names[cmd.Name] = true
	}

	// Then
	help := discord.dmText()
	if !strings.Contains(help, "@PC-Principal memory") || !strings.Contains(help, "@PC-Principal forget") {
		t.Fatalf("expected help to list memory and forget, got %q", help)
	}
	if !names["memory"] || !names["forget"] {
		t.Fatalf("expected memory and forget to be commands, got %v", names)
	}
}

func TestMemory_shows_the_members_own_records_in_a_DM_only(t *testing.T) {
	// Given
	standIn, url := newEchomancerStandIn(t, memberRecords()...)
	useMemberMemory(t, standIn, url, standIn.adminToken)
	discord := &memberMemoryDiscord{}
	s, m := memberCommand(t, "memory", discord)

	// When: through the same path a live mention takes
	BotMention(s, m)

	// Then
	if len(discord.inChannel) != 0 {
		t.Fatalf("expected nothing written in the channel, got %#v", discord.inChannel)
	}
	if len(discord.dmOpenedFor) != 1 || discord.dmOpenedFor[0] != "user-1" {
		t.Fatalf("expected a DM opened with the author, got %v", discord.dmOpenedFor)
	}
	dm := discord.dmText()
	for _, want := range []string{"user-1 likes rocket league", "user-1 said hi in general", "user-1 has a birthday in May", "(3)", "forget"} {
		if !strings.Contains(dm, want) {
			t.Fatalf("expected the DM to contain %q, got %q", want, dm)
		}
	}
	for _, unwanted := range []string{"user-2", "user-3", "another server", "in a DM"} {
		if strings.Contains(dm, unwanted) {
			t.Fatalf("expected the DM not to contain %q, got %q", unwanted, dm)
		}
	}
	for _, sent := range discord.dm {
		if sent.AllowedMentions == nil || len(sent.AllowedMentions.Parse) != 0 {
			t.Fatalf("expected the DM to ping no one, got %#v", sent.AllowedMentions)
		}
	}
	requests := standIn.seen()
	if len(requests) != 1 || requests[0].Path != "/v1/memories/list" || requests[0].Status != http.StatusOK || requests[0].Bearer != standIn.serviceToken {
		t.Fatalf("expected one accepted list request with the service token, got %#v", requests)
	}
}

func TestMemory_in_a_direct_message_shows_what_is_kept_from_DMs(t *testing.T) {
	// Given
	standIn, url := newEchomancerStandIn(t, memberRecords()...)
	useMemberMemory(t, standIn, url, standIn.adminToken)
	discord := &memberMemoryDiscord{}
	s, m := memberCommand(t, "memory", discord)
	m.GuildID = ""
	m.Member = nil

	// When
	ShowMemory(s, m)

	// Then
	dm := discord.dmText()
	if !strings.Contains(dm, "user-1 asked something in a DM") || strings.Contains(dm, "rocket league") {
		t.Fatalf("expected the DM space's records, got %q", dm)
	}
}

func TestMemory_with_nothing_stored_says_so(t *testing.T) {
	// Given
	standIn, url := newEchomancerStandIn(t)
	useMemberMemory(t, standIn, url, standIn.adminToken)
	discord := &memberMemoryDiscord{}
	s, m := memberCommand(t, "memory", discord)

	// When
	ShowMemory(s, m)

	// Then
	if dm := discord.dmText(); !strings.Contains(dm, "don't have anything stored about you") {
		t.Fatalf("expected an answer that nothing is stored, got %q", dm)
	}
}

func TestMemory_when_the_DM_cannot_be_sent_says_so_in_the_channel_without_the_records(t *testing.T) {
	// Given
	standIn, url := newEchomancerStandIn(t, memberRecords()...)
	useMemberMemory(t, standIn, url, standIn.adminToken)
	discord := &memberMemoryDiscord{dmRefused: true}
	s, m := memberCommand(t, "memory", discord)

	// When
	ShowMemory(s, m)

	// Then
	if len(discord.inChannel) != 1 || discord.inChannel[0].Content != memoryDMFailed {
		t.Fatalf("expected only the DM failure note in the channel, got %#v", discord.inChannel)
	}
}

func TestForget_erases_only_the_requesting_members_records(t *testing.T) {
	// Given
	standIn, url := newEchomancerStandIn(t, memberRecords()...)
	useMemberMemory(t, standIn, url, standIn.adminToken)
	discord := &memberMemoryDiscord{}
	// Another member is named in the command: it must not change whose
	// records go.
	s, m := memberCommand(t, "forget confirm <@user-2>", discord)
	m.Mentions = append(m.Mentions, &discordgo.User{ID: "user-2"})

	// When: through the same path a live mention takes
	BotMention(s, m)

	// Then
	if got := recordIDs(standIn.remaining()); got != "r6,r7,r8" {
		t.Fatalf("expected only user-1's records erased, in every space, got remaining %s", got)
	}
	requests := standIn.seen()
	if len(requests) != 1 || requests[0].Path != "/v1/scope/purge" || requests[0].Status != http.StatusOK {
		t.Fatalf("expected one accepted purge, got %#v", requests)
	}
	if requests[0].Bearer != standIn.adminToken || requests[0].Body["user_id"] != "user-1" || requests[0].Body["dry_run"] != false {
		t.Fatalf("expected a real purge of user-1 with the admin token, got %#v", requests[0])
	}
	if dm := discord.dmText(); !strings.Contains(dm, "Done.") || !strings.Contains(dm, "3 messages") || !strings.Contains(dm, "2 facts") {
		t.Fatalf("expected a DM saying what was erased, got %q", dm)
	}
	if len(discord.inChannel) != 0 {
		t.Fatalf("expected nothing written in the channel, got %#v", discord.inChannel)
	}
}

func TestForget_without_confirm_erases_nothing(t *testing.T) {
	// Given
	standIn, url := newEchomancerStandIn(t, memberRecords()...)
	useMemberMemory(t, standIn, url, standIn.adminToken)
	discord := &memberMemoryDiscord{}
	s, m := memberCommand(t, "forget", discord)

	// When
	ForgetMemory(s, m)

	// Then
	if got := recordIDs(standIn.remaining()); got != "r1,r2,r3,r4,r5,r6,r7,r8" {
		t.Fatalf("expected every record kept, got %s", got)
	}
	requests := standIn.seen()
	if len(requests) != 1 || requests[0].Body["dry_run"] != true || requests[0].Status != http.StatusOK {
		t.Fatalf("expected one dry-run purge, got %#v", requests)
	}
	if dm := discord.dmText(); !strings.Contains(dm, "forget confirm") || !strings.Contains(dm, "can't be undone") || !strings.Contains(dm, "3 messages") {
		t.Fatalf("expected a DM asking to confirm, with what would go, got %q", dm)
	}
}

func TestForget_without_the_admin_token_erases_nothing_and_says_it_is_not_set_up(t *testing.T) {
	// Given
	standIn, url := newEchomancerStandIn(t, memberRecords()...)
	useMemberMemory(t, standIn, url, "")
	discord := &memberMemoryDiscord{}
	s, m := memberCommand(t, "forget confirm", discord)

	// When
	ForgetMemory(s, m)

	// Then
	if len(standIn.seen()) != 0 {
		t.Fatalf("expected no request without the admin token, got %#v", standIn.seen())
	}
	if dm := discord.dmText(); dm != forgetNotSetUp {
		t.Fatalf("expected the not-set-up answer, got %q", dm)
	}
}

func TestForget_when_the_service_has_purge_off_erases_nothing_and_says_so(t *testing.T) {
	// Given
	standIn, url := newEchomancerStandIn(t, memberRecords()...)
	standIn.purgeEnabled = false
	useMemberMemory(t, standIn, url, standIn.adminToken)
	discord := &memberMemoryDiscord{}
	s, m := memberCommand(t, "forget confirm", discord)

	// When
	ForgetMemory(s, m)

	// Then
	if got := recordIDs(standIn.remaining()); got != "r1,r2,r3,r4,r5,r6,r7,r8" {
		t.Fatalf("expected every record kept, got %s", got)
	}
	if dm := discord.dmText(); dm != forgetRefused {
		t.Fatalf("expected the refused answer, got %q", dm)
	}
}

func TestEchomancerStandIn_refuses_what_the_service_refuses(t *testing.T) {
	standIn, url := newEchomancerStandIn(t, memberRecords()...)
	post := func(path string, bearer string, body string) int {
		req, _ := http.NewRequest(http.MethodPost, url+path, strings.NewReader(body))
		if bearer != "" {
			req.Header.Set("Authorization", "Bearer "+bearer)
		}
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatalf("post %s: %v", path, err)
		}
		resp.Body.Close()
		return resp.StatusCode
	}
	scope := `{"tenant_id":"bromigos","space_id":"guild-1","agent_id":"pc-principal","session_id":"guild:guild-1","user_id":"user-1","visibility":"guild"}`
	cases := []struct {
		name   string
		path   string
		bearer string
		body   string
		want   int
	}{
		{"purge with the service token", "/v1/scope/purge", standIn.serviceToken, `{"tenant_id":"bromigos","user_id":"user-1","dry_run":false}`, http.StatusForbidden},
		{"purge with no token", "/v1/scope/purge", "", `{"tenant_id":"bromigos","user_id":"user-1","dry_run":false}`, http.StatusUnauthorized},
		{"purge of the whole tenant", "/v1/scope/purge", standIn.adminToken, `{"tenant_id":"bromigos","dry_run":false}`, http.StatusUnprocessableEntity},
		{"purge with an unknown field", "/v1/scope/purge", standIn.adminToken, `{"tenant_id":"bromigos","user_id":"user-1","dry_run":false,"everything":true}`, http.StatusUnprocessableEntity},
		{"purge with an empty user id", "/v1/scope/purge", standIn.adminToken, `{"tenant_id":"bromigos","user_id":"","dry_run":false}`, http.StatusUnprocessableEntity},
		{"purge of another tenant", "/v1/scope/purge", standIn.adminToken, `{"tenant_id":"another-tenant","user_id":"user-1","dry_run":false}`, http.StatusForbidden},
		{"list with the admin token", "/v1/memories/list", standIn.adminToken, `{"scope":` + scope + `}`, http.StatusUnauthorized},
		{"list with an unknown field", "/v1/memories/list", standIn.serviceToken, `{"scope":` + scope + `,"user":"user-2"}`, http.StatusUnprocessableEntity},
		{"list with a page too large", "/v1/memories/list", standIn.serviceToken, `{"scope":` + scope + `,"page_size":201}`, http.StatusUnprocessableEntity},
		{"list with no user id", "/v1/memories/list", standIn.serviceToken, `{"scope":{"tenant_id":"bromigos","space_id":"guild-1","agent_id":"a","session_id":"s","visibility":"guild"}}`, http.StatusUnprocessableEntity},
		{"an unserved route", "/v1/memories/delete_all", standIn.adminToken, `{}`, http.StatusNotFound},
	}
	for _, tc := range cases {
		if got := post(tc.path, tc.bearer, tc.body); got != tc.want {
			t.Errorf("%s: expected %d, got %d", tc.name, tc.want, got)
		}
	}
	// A purge with no dry_run is a dry run.
	if got := post("/v1/scope/purge", standIn.adminToken, `{"tenant_id":"bromigos","user_id":"user-1"}`); got != http.StatusOK {
		t.Fatalf("expected a purge without dry_run to be accepted, got %d", got)
	}
	if got := recordIDs(standIn.remaining()); got != "r1,r2,r3,r4,r5,r6,r7,r8" {
		t.Fatalf("expected refused requests and a default dry run to erase nothing, got remaining %s", got)
	}
	standIn.purgeEnabled = false
	if got := post("/v1/scope/purge", standIn.adminToken, `{"tenant_id":"bromigos","user_id":"user-1","dry_run":false}`); got != http.StatusForbidden {
		t.Fatalf("expected 403 with purge off, got %d", got)
	}
}
