package bill

import (
	"context"
	"log/slog"
	"slices"
	"time"
)

const retryAfter = 5 * time.Minute

// Missing is someone who still has to pay a round.
type Missing struct {
	Name    string
	Discord string
	Amount  int64
}

// OpenRound is a round and the people missing from it.
type OpenRound struct {
	ID      string
	Date    string
	Missing []Missing
}

// Reminder is what a message says.
type Reminder struct {
	Channel  string
	ID       string // the bill's
	Bill     string
	Note     string
	Currency string
	Rounds   []OpenRound
	// Test marks a message that only checks the channel: it must tag nobody.
	Test bool
}

// Sender delivers reminders. Its errors are shown to admins.
type Sender interface {
	Send(ctx context.Context, r Reminder) error
}

// Reminder lists who still has to pay.
func (d *Data) Reminder(b *Bill) Reminder {
	r := Reminder{Channel: b.Channel, ID: b.ID, Bill: b.Name, Note: b.Note, Currency: b.Currency}
	for _, o := range b.Rounds {
		if !o.Open() {
			continue
		}
		n := OpenRound{ID: o.ID, Date: o.Date}
		for _, due := range o.Dues {
			if p := d.Person(due.Person); due.missing() && p != nil {
				n.Missing = append(n.Missing, Missing{Name: p.Name, Discord: p.Discord, Amount: due.Amount})
			}
		}
		r.Rounds = append(r.Rounds, n)
	}
	return r
}

// Reminders opens the rounds that are due and sends each bill's message for
// the day: at its time, once a day, until everyone paid.
type Reminders struct {
	Store    *Store
	Sender   Sender
	Location *time.Location
	Log      *slog.Logger
}

// Run checks the bills every 30 seconds.
func (m *Reminders) Run(ctx context.Context) {
	t := time.NewTicker(30 * time.Second)
	defer t.Stop()
	for {
		m.Tick(ctx, time.Now())
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

// Tick does what is due at that moment.
func (m *Reminders) Tick(ctx context.Context, now time.Time) {
	local := now.In(m.Location)
	today, clock := local.Format(time.DateOnly), local.Format("15:04")

	due := func(b *Bill) bool {
		return !b.Paused && b.Next != "" && (b.Next < today || (b.Next == today && clock >= b.Schedule.At))
	}
	bills := m.Store.Read().Bills
	if slices.ContainsFunc(bills, func(b Bill) bool { return due(&b) }) {
		err := m.Store.Update(func(d *Data) error {
			for i := range d.Bills {
				if b := &d.Bills[i]; due(b) {
					b.open(today, clock)
				}
			}
			return nil
		})
		if err != nil {
			m.Log.Warn("save the new rounds", "error", err)
			return
		}
	}

	for _, b := range m.Store.Read().Bills {
		// Read again: someone may have paid while the previous message went out.
		d := m.Store.Read()
		cur := d.Bill(b.ID)
		if cur == nil || cur.Paused || cur.Channel == "" || cur.LastSent >= today || clock < cur.Schedule.At || now.Before(cur.Retry) ||
			!slices.ContainsFunc(cur.Rounds, Round.Open) {
			continue
		}
		sent := m.Sender.Send(ctx, d.Reminder(cur))
		if ctx.Err() != nil && sent != nil {
			return
		}
		if sent != nil {
			m.Log.Warn("reminder not sent", "bill", b.ID, "error", sent)
		} else {
			m.Log.Info("reminder sent", "bill", b.ID)
		}
		err := m.Store.Update(func(d *Data) error {
			b := d.Bill(b.ID)
			switch {
			case b == nil:
			case sent != nil:
				b.Problem, b.Retry = sent.Error(), now.Add(retryAfter)
			default:
				b.LastSent, b.Problem, b.Retry = today, "", time.Time{}
			}
			return nil
		})
		if err != nil {
			m.Log.Warn("save the reminder", "error", err)
		}
	}
}
