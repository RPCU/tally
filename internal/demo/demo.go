// Package demo is made-up data for trying the page.
package demo

import (
	"context"
	"log/slog"
	"time"

	"github.com/RPCU/tally/internal/bill"
	"github.com/RPCU/tally/internal/server"
)

// Store returns a store with a few bills. The demo user is Alex.
func Store() *bill.Store {
	d := bill.Data{Accounts: []bill.Account{
		{Subject: "demo", Name: "Alex Demo", Username: "alex"},
		{Subject: "demo-2", Name: "Sam Demo", Username: "sam"},
	}}
	for _, p := range []bill.Person{{Name: "Alex", Account: "demo"}, {Name: "Sam", Discord: "100000000000000001"}, {Name: "Charlie", Discord: "100000000000000002"}, {Name: "Robin"}} {
		must(d.SavePerson(p))
	}
	id := func(i int) string { return d.People[i].ID }
	now := time.Now()
	month := time.Date(now.Year(), now.Month()-2, 1, 0, 0, 0, 0, time.UTC).Format(time.DateOnly)
	add := func(s bill.Settings) string {
		b, err := d.AddBill(s, month)
		must(err)
		return b
	}
	host := add(bill.Settings{
		Name:     "Hetzner",
		Channel:  "200000000000000001",
		Note:     "Bank transfer to Alex, with the month as the reference.",
		Currency: "EUR",
		Owners:   []string{id(0)},
		Shares:   []bill.Share{{Person: id(0), Amount: 4334, Payer: true}, {Person: id(1), Amount: 4333}, {Person: id(2), Amount: 4333}},
		Schedule: bill.Schedule{Start: month, Every: 1, Unit: "month", At: "00:00"},
	})
	add(bill.Settings{
		Name: "Domain name", Currency: "EUR", Owners: []string{id(1)},
		Shares:   []bill.Share{{Person: id(0), Amount: 600}, {Person: id(3), Amount: 600}},
		Schedule: bill.Schedule{Start: now.AddDate(0, 1, 0).Format(time.DateOnly), Every: 1, Unit: "year", At: "10:00"},
	})
	s := bill.Memory(d)
	m := bill.Reminders{Store: s, Sender: Chat{Log: slog.New(slog.DiscardHandler)}, Location: time.UTC, Log: slog.New(slog.DiscardHandler)}
	m.Tick(context.Background(), now)
	must(s.Update(func(d *bill.Data) error {
		rounds := d.Bill(host).Rounds
		for i, r := range rounds {
			must(d.SetPaid(host, r.ID, id(1), true, id(0), now.AddDate(0, i-len(rounds), 3)))
			if i < len(rounds)-1 {
				must(d.SetPaid(host, r.ID, id(2), true, id(0), now.AddDate(0, i-len(rounds), 5)))
			}
		}
		return nil
	}))
	return s
}

func must(err error) {
	if err != nil {
		panic(err)
	}
}

// Chat writes to the log instead of Discord.
type Chat struct{ Log *slog.Logger }

// Send logs that a message would have gone out.
func (s Chat) Send(_ context.Context, r bill.Reminder) (string, error) {
	s.Log.Info("demo: nothing sent", "bill", r.Bill, "test", r.Test)
	return "", nil
}

// Refresh has no message to change.
func (s Chat) Refresh(string) {}

// Status lists made-up channels.
func (s Chat) Status() server.ChatStatus {
	return server.ChatStatus{Configured: true, Connected: true, Channels: []server.Channel{
		{ID: "200000000000000001", Name: "Demo / #bills"}, {ID: "200000000000000002", Name: "Demo / #general"},
	}}
}
