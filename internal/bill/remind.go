package bill

import (
	"context"
	"errors"
	"log/slog"
	"slices"
	"sync"
	"time"
)

const (
	retryAfter  = 5 * time.Minute
	sendTimeout = 20 * time.Second
)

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
	Paid    []string // names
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

// Sender delivers reminders and returns the message's ID. Its errors are shown
// to admins.
type Sender interface {
	Send(ctx context.Context, r Reminder) (string, error)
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
			switch p := d.Person(due.Person); {
			case p == nil:
			case due.missing():
				n.Missing = append(n.Missing, Missing{Name: p.Name, Discord: p.Discord, Amount: due.Amount})
			case due.Paid && !due.Payer:
				n.Paid = append(n.Paid, p.Name)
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

	mu sync.Mutex // one message at a time, or a day could get two
	// sent is the last day of each bill's message, in case it can't be saved:
	// everyone would be tagged again and again.
	sent map[string]string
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

// send posts a message. Once started it is not given up because the app stops
// or the page closes: it may be out already, and has to be remembered.
func (m *Reminders) send(ctx context.Context, r Reminder, today string) (Message, error) {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), sendTimeout)
	defer cancel()
	id, err := m.Sender.Send(ctx, r)
	if err == nil {
		if m.sent == nil {
			m.sent = map[string]string{}
		}
		m.sent[r.ID] = today
	}
	return Message{Channel: r.Channel, ID: id}, err
}

// Tick does what is due at that moment.
func (m *Reminders) Tick(ctx context.Context, now time.Time) {
	m.mu.Lock()
	defer m.mu.Unlock()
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
		if ctx.Err() != nil {
			return
		}
		// Read again: someone may have paid while the previous message went out.
		d := m.Store.Read()
		cur := d.Bill(b.ID)
		if cur == nil || cur.Paused || cur.Channel == "" || max(cur.LastSent, m.sent[b.ID]) >= today || clock < cur.Schedule.At || now.Before(cur.Retry) ||
			!slices.ContainsFunc(cur.Rounds, Round.Open) {
			continue
		}
		message, sent := m.send(ctx, d.Reminder(cur), today)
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
				b.LastSent, b.Message, b.Problem, b.Retry = today, message, "", time.Time{}
			}
			return nil
		})
		if err != nil {
			m.Log.Warn("save the reminder", "error", err)
		}
	}
}

// Now sends a bill's message at once, in place of today's. If nobody owes
// anything, it asks for the next date early.
func (m *Reminders) Now(ctx context.Context, id string, now time.Time) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	early := ""
	err := m.Store.Update(func(d *Data) error {
		b := d.Bill(id)
		switch {
		case b == nil:
			return ErrNotFound
		case b.Channel == "":
			return errors.New("This bill has no Discord channel yet.")
		case slices.ContainsFunc(b.Rounds, Round.Open):
			return nil
		case b.Next == "":
			return errors.New("Everyone paid, and this bill doesn't come back.")
		}
		early = b.Next
		b.openNext()
		if !slices.ContainsFunc(b.Rounds, Round.Open) {
			return errors.New("Nobody has anything to pay on this bill.")
		}
		return nil
	})
	if err != nil {
		return err
	}
	d := m.Store.Read()
	b := d.Bill(id)
	if b == nil {
		return ErrNotFound
	}
	today := now.In(m.Location).Format(time.DateOnly)
	message, sent := m.send(ctx, d.Reminder(b), today)
	err = m.Store.Update(func(d *Data) error {
		b := d.Bill(id)
		switch {
		case b == nil:
		case sent == nil:
			b.LastSent, b.Message, b.Problem, b.Retry = today, message, "", time.Time{}
		case early != "":
			// Nobody was told: as if it had not been asked.
			b.Next = early
			b.Rounds = slices.DeleteFunc(b.Rounds, func(r Round) bool { return r.Date == early })
		}
		return nil
	})
	if sent != nil {
		return &SendError{sent}
	}
	return err
}

// SendError means the message didn't go out.
type SendError struct{ Err error }

func (e *SendError) Error() string { return "Not sent: " + e.Err.Error() + "." }
