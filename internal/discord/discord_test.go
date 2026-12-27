package discord

import (
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/bwmarrin/discordgo"

	"github.com/RPCU/tally/internal/bill"
)

func TestTagsOnlyTheMissing(t *testing.T) {
	m := build(bill.Reminder{ID: "b", Bill: "Hetz*ner @everyone", Note: "IBAN", Currency: "EUR", Rounds: []bill.OpenRound{
		{ID: "r1", Date: "2027-01-01", Missing: []bill.Missing{{Name: "Sam", Discord: "100000000000000001", Amount: 1234}, {Name: "Rob_in", Amount: 5}}},
		{ID: "r2", Date: "2027-02-01", Missing: []bill.Missing{{Name: "Sam", Discord: "100000000000000001", Amount: 1234}}},
	}}, "https://tally.test")
	b, _ := json.Marshal(m.mentions)
	if !strings.Contains(string(b), `"parse":[]`) || !slices.Equal(m.mentions.Users, []string{"100000000000000001"}) {
		t.Errorf("tags %s", b)
	}
	if strings.Count(m.content, "<@100000000000000001>") != 1 || !strings.Contains(m.content, `Rob\_in`) || strings.Contains(m.content, "@everyone") {
		t.Error(m.content)
	}
	if d := m.embeds[0].Description; !strings.Contains(d, "> ⏳ Sam · **€12.34**") || !strings.Contains(d, "€0.05") || !strings.Contains(d, "1 February 2027") {
		t.Error(d)
	}
	row := m.buttons[0].(discordgo.ActionsRow).Components
	if len(row) != 2 || row[1].(discordgo.Button).CustomID != "paid:b:r2" || row[1].(discordgo.Button).Label != "I paid 1 Feb 2027" {
		t.Errorf("%+v", row)
	}
}

func TestLongReminder(t *testing.T) {
	for _, people := range []int{1, 50} {
		r := bill.Reminder{Bill: "Big", Currency: "EUR", Note: strings.Repeat("*", 500)}
		for range 60 {
			o := bill.OpenRound{Date: "2027-01-01"}
			for j := range people {
				o.Missing = append(
					o.Missing,
					bill.Missing{Name: strings.Repeat("_", 60), Discord: "1000000000000000" + string(rune('0'+j/10)) + string(rune('0'+j%10))},
				)
			}
			r.Rounds = append(r.Rounds, o)
		}
		m := build(r, "")
		if len([]rune(m.embeds[0].Description)) > 4096 || len([]rune(m.content)) > 2000 || len(m.mentions.Users) != people || len(m.buttons) > 5 {
			t.Errorf("%d, %d, %d, %d", len(m.embeds[0].Description), len(m.content), len(m.mentions.Users), len(m.buttons))
		}
	}
}

func TestNote(t *testing.T) {
	for note, want := range map[string]string{
		"To *me*\n# IBAN a_b":           "To \\*me\\*\n\\# IBAN a\\_b",
		"https://pay.test/a_b_c, a_b":   "https://pay.test/a_b_c, a\\_b",
		"[free](https://evil.test/a_b)": "\\[free](https://evil.test/a_b)",
	} {
		if got := escapeNote(note); got != want {
			t.Errorf("%q: %q", note, got)
		}
	}
}

func click(id, user string) *discordgo.Interaction {
	return &discordgo.Interaction{
		Type: discordgo.InteractionMessageComponent, Member: &discordgo.Member{User: &discordgo.User{ID: user}},
		Data: discordgo.MessageComponentInteractionData{CustomID: id},
	}
}

func TestClick(t *testing.T) {
	var d bill.Data
	for _, p := range []bill.Person{{Name: "Sam", Discord: "100000000000000001"}, {Name: "Robin", Discord: "100000000000000002"}} {
		if err := d.SavePerson(p); err != nil {
			t.Fatal(err)
		}
	}
	id, err := d.AddBill(bill.Settings{
		Name: "Hetzner", Currency: "EUR", Shares: []bill.Share{{Person: d.People[0].ID, Amount: 1}, {Person: d.People[1].ID, Amount: 1}},
		Schedule: bill.Schedule{Start: "2027-01-01", At: "00:00"},
	}, "2027-01-01")
	if err != nil {
		t.Fatal(err)
	}
	store := bill.Memory(d)
	quiet := slog.New(slog.DiscardHandler)
	bot, _ := New("", "", store, quiet)
	(&bill.Reminders{Store: store, Sender: bot, Location: time.UTC, Log: quiet}).Tick(t.Context(), time.Date(2027, 1, 1, 9, 0, 0, 0, time.UTC))
	button := "paid:" + id + ":" + store.Read().Bills[0].Rounds[0].ID

	for _, i := range []*discordgo.Interaction{
		click(button, "999999999999999999"), click("paid:x:y", "100000000000000001"), click("other", "100000000000000001"),
	} {
		if a := bot.answer(i); a.Data.Flags != discordgo.MessageFlagsEphemeral {
			t.Errorf("%+v", a.Data)
		}
	}
	a := bot.answer(click(button, "100000000000000001"))
	if a.Type != discordgo.InteractionResponseUpdateMessage || strings.Contains(a.Data.Content, "<@100000000000000001>") ||
		!strings.Contains(a.Data.Content, "<@100000000000000002>") || len(a.Data.Components) != 1 {
		t.Errorf("%+v", a.Data)
	}
	a = bot.answer(click(button, "100000000000000002"))
	b, _ := json.Marshal(a)
	if !strings.Contains(string(b), `"parse":[]`) {
		t.Errorf("mentions: %s", b)
	}
	if !strings.Contains(string(b), "Everyone has paid") || !strings.Contains(string(b), `"components":[]`) || strings.Contains(string(b), "<@") {
		t.Errorf("%s", b)
	}
}

// TestLastMessageFollows sends to a fake Discord, then pays on the page.
func TestLastMessageFollows(t *testing.T) {
	var calls []string
	var last string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		calls, last = append(calls, r.Method+" "+r.URL.Path), string(b)
		w.Header().Set("Content-Type", "application/json")
		io.WriteString(w, `{"id":"77"}`)
	}))
	defer srv.Close()
	defer func(old string) { discordgo.EndpointChannels = old }(discordgo.EndpointChannels)
	discordgo.EndpointChannels = srv.URL + "/"

	d := bill.Data{People: []bill.Person{{ID: "a", Name: "Sam", Discord: "100000000000000001"}, {ID: "b", Name: "Robin", Discord: "100000000000000002"}}}
	id, err := d.AddBill(bill.Settings{
		Name: "Hetzner", Currency: "EUR", Channel: "200000000000000000", Shares: []bill.Share{{Person: "a", Amount: 1}, {Person: "b", Amount: 1}},
		Schedule: bill.Schedule{Start: "2027-01-01", At: "00:00"},
	}, "2027-01-01")
	if err != nil {
		t.Fatal(err)
	}
	store, quiet := bill.Memory(d), slog.New(slog.DiscardHandler)
	bot, err := New("token", "", store, quiet)
	if err != nil {
		t.Fatal(err)
	}
	bot.Refresh(id) // nothing was sent yet
	now := time.Date(2027, 1, 1, 9, 0, 0, 0, time.UTC)
	(&bill.Reminders{Store: store, Sender: bot, Location: time.UTC, Log: quiet}).Tick(t.Context(), now)
	for _, who := range []string{"a", "b"} {
		if err := store.Update(func(d *bill.Data) error { return d.SetPaid(id, d.Bills[0].Rounds[0].ID, who, true, who, now) }); err != nil {
			t.Fatal(err)
		}
		bot.Refresh(id)
		if strings.Contains(last, "<@100000000000000001>") || !strings.Contains(last, `"parse":[]`) || strings.Contains(last, `"users"`) {
			t.Error(last)
		}
	}
	if !strings.Contains(last, "Everyone has paid") || !strings.Contains(last, `"components":[]`) || !strings.Contains(last, `"content":""`) {
		t.Error(last)
	}
	want := "POST /200000000000000000/messages,PATCH /200000000000000000/messages/77,PATCH /200000000000000000/messages/77"
	if got := strings.Join(calls, ","); got != want {
		t.Error(got)
	}
}

func TestErrorsHideTheAddress(t *testing.T) {
	err := safe(&url.Error{Op: "Post", URL: "https://discord.com/api/interactions/1/secret-token/callback", Err: errors.New("timeout")})
	if strings.Contains(err.Error(), "secret-token") {
		t.Error(err)
	}
}
