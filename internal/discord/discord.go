// Package discord is the bot: it sends the reminders and answers their
// buttons. It connects to Discord, so nothing has to reach the app from outside.
package discord

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"

	"github.com/bwmarrin/discordgo"

	"github.com/RPCU/tally/internal/bill"
	"github.com/RPCU/tally/internal/server"
)

const (
	maxDescription = 3800 // Discord allows 4096
	maxButtons     = 25
	permissions    = discordgo.PermissionViewChannel | discordgo.PermissionSendMessages | discordgo.PermissionEmbedLinks
	color          = 0x4FB3E8
)

// Bot is the Discord side of the app.
type Bot struct {
	page    string // linked from the messages
	store   *bill.Store
	log     *slog.Logger
	session *discordgo.Session // nil without a token
}

// New prepares the bot. Without a token it stays off.
func New(token, page string, store *bill.Store, log *slog.Logger) (*Bot, error) {
	b := &Bot{page: page, store: store, log: log}
	if token == "" {
		return b, nil
	}
	s, err := discordgo.New("Bot " + token)
	if err != nil {
		return nil, err
	}
	discordgo.Logger = func(_, _ int, format string, a ...any) { log.Warn("discord", "message", fmt.Sprintf(format, a...)) }
	s.Identify.Intents = discordgo.IntentsGuilds // the list of channels
	s.Client = &http.Client{Timeout: 15 * time.Second}
	s.AddHandler(func(_ *discordgo.Session, i *discordgo.InteractionCreate) { b.clicked(i.Interaction) })
	b.session = s
	return b, nil
}

// Run keeps the bot connected.
func (b *Bot) Run(ctx context.Context) {
	if b.session == nil {
		b.log.Warn("no TALLY_DISCORD_TOKEN: reminders are off")
		return
	}
	for {
		// Once open, the library reconnects by itself.
		err := b.session.Open()
		if err == nil {
			b.log.Info("connected to Discord")
			break
		}
		b.log.Warn("connect to Discord", "error", safe(err))
		select {
		case <-ctx.Done():
			return
		case <-time.After(time.Minute):
		}
	}
	<-ctx.Done()
	b.session.Close()
}

// Status lists the channels the bot can see.
func (b *Bot) Status() server.ChatStatus {
	out := server.ChatStatus{Channels: []server.Channel{}}
	if b.session == nil {
		return out
	}
	out.Configured = true
	state := b.session.State
	state.RLock()
	defer state.RUnlock()
	if state.User == nil {
		return out
	}
	out.Connected = true
	out.Invite = fmt.Sprintf("https://discord.com/oauth2/authorize?client_id=%s&scope=bot&permissions=%d", state.User.ID, permissions)
	for _, g := range state.Guilds {
		for _, c := range g.Channels {
			if c.Type == discordgo.ChannelTypeGuildText || c.Type == discordgo.ChannelTypeGuildNews {
				out.Channels = append(out.Channels, server.Channel{ID: c.ID, Name: g.Name + " / #" + c.Name})
			}
		}
	}
	slices.SortFunc(out.Channels, func(x, y server.Channel) int { return strings.Compare(x.Name, y.Name) })
	return out
}

var escaper = strings.NewReplacer(`\`, `\\`, "*", `\*`, "_", `\_`, "~", `\~`, "`", "\\`", "|", `\|`, "<", `\<`, "[", `\[`, "@", "@\u200b", "\n", " ")

var symbols = map[string]string{"EUR": "€", "USD": "$", "GBP": "£"}

func money(cents int64, currency string) string {
	n := fmt.Sprintf("%d.%02d", cents/100, cents%100)
	if s, ok := symbols[currency]; ok {
		return s + n
	}
	return n + " " + currency
}

type message struct {
	content  string
	embeds   []*discordgo.MessageEmbed
	buttons  []discordgo.MessageComponent
	mentions *discordgo.MessageAllowedMentions
}

func build(r bill.Reminder, page string) message {
	// Nobody but the listed users, whatever the names contain.
	m := message{mentions: &discordgo.MessageAllowedMentions{Parse: []discordgo.AllowedMentionType{}}}
	if r.Test {
		m.content = "Test message from Tally: reminders for **" + escaper.Replace(r.Bill) + "** will arrive here."
		return m
	}
	if len(r.Rounds) == 0 {
		m.content = "✅ **" + escaper.Replace(r.Bill) + "**: everyone paid, thank you!"
		return m
	}
	var tags, lines []string
	size, cut := 0, false
	for i, o := range r.Rounds {
		day, _ := time.Parse(time.DateOnly, o.Date)
		var text strings.Builder
		fmt.Fprintf(&text, "**%s**\n", day.Format("2 January 2006"))
		for _, p := range o.Missing {
			fmt.Fprintf(&text, "%s: %s\n", escaper.Replace(p.Name), money(p.Amount, r.Currency))
			// Without a Discord ID, the name in plain text.
			tag := escaper.Replace(p.Name)
			if p.Discord != "" {
				tag = "<@" + p.Discord + ">"
			}
			if !slices.Contains(tags, tag) {
				tags = append(tags, tag)
				if p.Discord != "" {
					m.mentions.Users = append(m.mentions.Users, p.Discord)
				}
			}
		}
		// Oldest first; what doesn't fit is still tagged above.
		if size += text.Len(); size > maxDescription-2*len(r.Note) || i >= maxButtons {
			if !cut {
				lines = append(lines, fmt.Sprintf("…and %d more unpaid dates", len(r.Rounds)-i))
			}
			cut = true
			continue
		}
		lines = append(lines, text.String())
		label := "I paid"
		if len(r.Rounds) > 1 {
			label += " " + day.Format("2 Jan 2006")
		}
		button := discordgo.Button{Label: label, Style: discordgo.SuccessButton, CustomID: "paid:" + r.ID + ":" + o.ID}
		if i%5 == 0 {
			m.buttons = append(m.buttons, discordgo.ActionsRow{})
		}
		row := m.buttons[len(m.buttons)-1].(discordgo.ActionsRow)
		row.Components = append(row.Components, button)
		m.buttons[len(m.buttons)-1] = row
	}
	if r.Note != "" {
		lines = append(lines, escaper.Replace(r.Note))
	}
	m.content = "**" + escaper.Replace(r.Bill) + "** still has to be paid by " + strings.Join(tags, " ")
	if runes := []rune(m.content); len(runes) > 2000 {
		m.content = string(runes[:1999]) + "…"
	}
	m.embeds = []*discordgo.MessageEmbed{{Title: r.Bill, URL: page, Description: strings.Join(lines, "\n"), Color: color}}
	return m
}

// Send posts a reminder.
func (b *Bot) Send(ctx context.Context, r bill.Reminder) error {
	if b.session == nil {
		return errors.New("the Discord bot is not set up yet")
	}
	m := build(r, b.page)
	_, err := b.session.ChannelMessageSendComplex(r.Channel, &discordgo.MessageSend{
		Content: m.content, Embeds: m.embeds, Components: m.buttons, AllowedMentions: m.mentions,
	}, discordgo.WithContext(ctx))
	return safe(err)
}

// safe drops the address from an error (a button's holds a token) and puts the
// usual ones in words.
func safe(err error) error {
	var u *url.Error
	if errors.As(err, &u) {
		return fmt.Errorf("Discord did not answer: %w", u.Err)
	}
	var rest *discordgo.RESTError
	if errors.As(err, &rest) && rest.Response != nil {
		switch rest.Response.StatusCode {
		case http.StatusForbidden:
			return errors.New("the bot may not write in that channel")
		case http.StatusNotFound:
			return errors.New("Discord no longer has that channel")
		case http.StatusUnauthorized:
			return errors.New("Discord refused the bot's token")
		}
		return errors.New("Discord answered " + rest.Response.Status)
	}
	return err
}

// clicked answers a button. Discord says who clicked: nobody can click for
// someone else.
func (b *Bot) clicked(i *discordgo.Interaction) {
	if i.Type != discordgo.InteractionMessageComponent {
		return
	}
	if err := b.session.InteractionRespond(i, b.answer(i)); err != nil {
		b.log.Warn("answer a click", "error", safe(err))
	}
}

func (b *Bot) answer(i *discordgo.Interaction) *discordgo.InteractionResponse {
	who := i.User
	if i.Member != nil {
		who = i.Member.User
	}
	part := strings.Split(i.MessageComponentData().CustomID, ":")
	if who == nil || len(part) != 3 || part[0] != "paid" {
		return whisper("This button no longer works.")
	}
	err := b.store.Update(func(d *bill.Data) error { return d.Claim(part[1], part[2], who.ID, time.Now()) })
	switch {
	case errors.Is(err, bill.ErrNotFound):
		return whisper("This bill no longer exists.")
	case errors.Is(err, bill.ErrStranger):
		return whisper(err.Error())
	case err != nil:
		b.log.Warn("save a click", "error", err)
		return whisper("That didn't work. Try again in a minute.")
	}
	b.log.Info("audit", "action", "said they paid", "discord", who.ID, "bill", part[1], "round", part[2])
	// The message now lists who is left. An edit tags nobody again.
	d := b.store.Read()
	m := build(d.Reminder(d.Bill(part[1])), b.page)
	if m.embeds == nil {
		m.embeds, m.buttons = []*discordgo.MessageEmbed{}, []discordgo.MessageComponent{}
	}
	return &discordgo.InteractionResponse{Type: discordgo.InteractionResponseUpdateMessage, Data: &discordgo.InteractionResponseData{
		Content: m.content, Embeds: m.embeds, Components: m.buttons, AllowedMentions: &discordgo.MessageAllowedMentions{},
	}}
}

// whisper answers only the person who clicked.
func whisper(text string) *discordgo.InteractionResponse {
	return &discordgo.InteractionResponse{Type: discordgo.InteractionResponseChannelMessageWithSource, Data: &discordgo.InteractionResponseData{
		Content: text, Flags: discordgo.MessageFlagsEphemeral,
	}}
}
