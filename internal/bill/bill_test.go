package bill

import (
	"context"
	"errors"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

const channel = "200000000000000000"

func TestSchedule(t *testing.T) {
	for _, c := range []struct {
		s          Schedule
		from, want string
	}{
		{Schedule{Start: "2026-01-31", Every: 1, Unit: "month"}, "2026-02-01", "2026-02-28"},
		{Schedule{Start: "2026-01-31", Every: 1, Unit: "month"}, "2026-03-01", "2026-03-31"},
		{Schedule{Start: "2026-01-05", Every: 1, Unit: "month"}, "2026-01-05", "2026-01-05"},
		{Schedule{Start: "2026-01-05", Every: 3, Unit: "month"}, "2026-01-06", "2026-04-05"},
		{Schedule{Start: "2026-12-28", Every: 2, Unit: "week"}, "2026-12-29", "2027-01-11"},
		{Schedule{Start: "2028-02-29", Every: 1, Unit: "year"}, "2028-03-01", "2029-02-28"},
		{Schedule{Start: "2026-06-01"}, "2026-05-01", "2026-06-01"},
		{Schedule{Start: "2026-06-01"}, "2026-06-02", ""},
	} {
		if got := c.s.next(c.from); got != c.want {
			t.Errorf("%+v from %s: %s, not %s", c.s, c.from, got, c.want)
		}
	}
}

type outbox struct {
	sent []Reminder
	err  error
}

func (o *outbox) Send(_ context.Context, r Reminder) (string, error) {
	o.sent = append(o.sent, r)
	return "1", o.err
}

func (o *outbox) last() (names []string) {
	for _, r := range o.sent[len(o.sent)-1].Rounds {
		for _, m := range r.Missing {
			names = append(names, r.Date+" "+m.Name)
		}
	}
	return names
}

type world struct {
	*testing.T
	store *Store
	out   *outbox
	m     Reminders
	ids   map[string]string
	bill  string
}

// setup has a monthly bill: A pays it, B and C owe, only A can confirm.
func setup(t *testing.T) *world {
	paris, err := time.LoadLocation("Europe/Paris")
	if err != nil {
		t.Fatal(err)
	}
	w := &world{T: t, store: Memory(Data{}), out: &outbox{}, ids: map[string]string{}}
	w.m = Reminders{Store: w.store, Sender: w.out, Location: paris, Log: slog.New(slog.DiscardHandler)}
	w.do(func(d *Data) error {
		for i, n := range []string{"A", "B", "C"} {
			if err := d.SavePerson(Person{Name: n, Discord: "10000000000000000" + string(rune('0'+i))}); err != nil {
				return err
			}
			w.ids[n] = d.People[i].ID
		}
		w.bill, err = d.AddBill(w.settings(), "2026-12-25")
		return err
	})
	return w
}

func (w *world) settings() Settings {
	return Settings{
		Name: "Hetzner", Currency: "EUR", Channel: channel, Owners: []string{w.ids["A"]},
		Shares:   []Share{{Person: w.ids["A"], Amount: 1000, Payer: true}, {Person: w.ids["B"], Amount: 1000}, {Person: w.ids["C"], Amount: 1000}},
		Schedule: Schedule{Start: "2027-01-01", Every: 1, Unit: "month", At: "10:00"},
	}
}

func (w *world) do(f func(*Data) error) {
	w.Helper()
	if err := w.store.Update(f); err != nil {
		w.Fatal(err)
	}
}

// at ticks at a Paris time and returns how many messages went out.
func (w *world) at(when string) int {
	w.Helper()
	now, err := time.ParseInLocation("2006-01-02 15:04", when, w.m.Location)
	if err != nil {
		w.Fatal(err)
	}
	n := len(w.out.sent)
	w.m.Tick(context.Background(), now)
	return len(w.out.sent) - n
}

func (w *world) pay(round int, who string, paid bool) {
	w.Helper()
	w.do(func(d *Data) error {
		return d.SetPaid(w.bill, d.Bill(w.bill).Rounds[round].ID, w.ids[who], paid, w.ids["A"], time.Now())
	})
}

func (w *world) expect(want ...string) {
	w.Helper()
	if got := w.out.last(); !slices.Equal(got, want) {
		w.Errorf("message about %v, not %v", got, want)
	}
}

func TestDailyRemindersUntilPaid(t *testing.T) {
	w := setup(t)
	if w.at("2026-12-31 23:59") != 0 || w.at("2027-01-01 09:59") != 0 {
		t.Fatal("too early")
	}
	if w.at("2027-01-01 10:00") != 1 || w.at("2027-01-01 10:01") != 0 || w.at("2027-01-01 23:59") != 0 {
		t.Fatal("not once on the first day")
	}
	w.expect("2027-01-01 B", "2027-01-01 C")
	w.pay(0, "B", true)
	if w.at("2027-01-02 09:00") != 0 || w.at("2027-01-02 10:00") != 1 {
		t.Fatal("no reminder the next day")
	}
	w.expect("2027-01-01 C")
	w.pay(0, "C", true)
	if w.at("2027-01-03 10:00") != 0 {
		t.Fatal("reminded after everyone paid")
	}
	w.pay(0, "B", false)
	if w.at("2027-01-03 10:01") != 1 {
		t.Fatal("not reminded after a correction")
	}
	w.expect("2027-01-01 B")
	if w.at("2027-02-01 10:00") != 1 {
		t.Fatal("two rounds make one message")
	}
	w.expect("2027-01-01 B", "2027-02-01 B", "2027-02-01 C")
}

func TestFailedMessageIsRetried(t *testing.T) {
	w := setup(t)
	w.out.err = errors.New("down")
	if w.at("2027-01-01 10:00") != 1 || w.at("2027-01-01 10:01") != 0 || w.at("2027-01-01 10:05") != 1 {
		t.Error("retries are not 5 minutes apart")
	}
	if w.store.Read().Bill(w.bill).Problem != "down" {
		t.Error("the problem is not shown")
	}
	w.out.err = nil
	if w.at("2027-01-01 10:10") != 1 || w.at("2027-01-01 10:20") != 0 || w.store.Read().Bill(w.bill).Problem != "" {
		t.Error("did not recover")
	}
}

func TestUnsavedMessageIsNotRepeated(t *testing.T) {
	w := setup(t)
	w.at("2026-12-31 10:00")
	w.do(func(d *Data) error { d.Bill(w.bill).open("2027-01-01", "10:00"); return nil })
	// From here nothing can be saved.
	w.store.path = filepath.Join(t.TempDir(), "gone", "tally.json")
	if w.at("2027-01-01 10:00") != 1 || w.at("2027-01-01 10:01") != 0 {
		t.Error("everyone is tagged again when the file can't be written")
	}
	if w.at("2027-01-02 10:00") != 1 {
		t.Error("no message the next day")
	}
}

// slow is a sender whose message takes until the app was told to stop.
type slow struct{ stop context.CancelFunc }

func (s slow) Send(ctx context.Context, _ Reminder) (string, error) {
	s.stop()
	return "1", ctx.Err()
}

func TestStoppingKeepsWhatWasSent(t *testing.T) {
	now := time.Date(2027, 1, 1, 12, 0, 0, 0, time.UTC)
	for name, send := range map[string]func(*world, context.Context) error{
		"daily": func(w *world, ctx context.Context) error { w.m.Tick(ctx, now); return nil },
		"now":   func(w *world, ctx context.Context) error { return w.m.Now(ctx, w.bill, now) },
	} {
		w := setup(t)
		ctx, stop := context.WithCancel(t.Context())
		w.m.Sender = slow{stop}
		if err := send(w, ctx); err != nil || w.store.Read().Bill(w.bill).LastSent != "2027-01-01" {
			t.Errorf("%s: forgotten, so sent again: %v", name, err)
		}
	}
}

func TestLock(t *testing.T) {
	path := filepath.Join(t.TempDir(), "tally.json")
	if err := Lock(t.Context(), path); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 300*time.Millisecond)
	defer cancel()
	if err := Lock(ctx, path); err == nil {
		t.Error("two processes can use the file")
	}
}

func TestRemindNow(t *testing.T) {
	w := setup(t)
	remind := func(when string) error {
		now, err := time.ParseInLocation("2006-01-02 15:04", when, w.m.Location)
		if err != nil {
			t.Fatal(err)
		}
		return w.m.Now(t.Context(), w.bill, now)
	}
	// Nothing is due: the next date is asked early, unless the message fails.
	w.out.err = errors.New("down")
	var failed *SendError
	if err := remind("2026-12-25 09:00"); !errors.As(err, &failed) {
		t.Errorf("no send error: %v", err)
	}
	if b := w.store.Read().Bill(w.bill); b.Next != "2027-01-01" || len(b.Rounds) != 0 {
		t.Errorf("a failed message asked for money: %+v", b)
	}
	w.out.err = nil
	if err := remind("2026-12-25 09:00"); err != nil {
		t.Fatal(err)
	}
	w.expect("2027-01-01 B", "2027-01-01 C")
	if next := w.store.Read().Bill(w.bill).Next; next != "2027-02-01" {
		t.Error(next)
	}
	// It replaces the message of the day, and asks nobody who paid.
	if w.at("2026-12-25 10:00") != 0 || w.at("2026-12-26 10:00") != 1 {
		t.Error("the day got two messages, or the next none")
	}
	w.pay(0, "B", true)
	if err := remind("2026-12-26 18:00"); err != nil {
		t.Fatal(err)
	}
	w.expect("2027-01-01 C")
	if w.at("2027-01-01 10:00") != 1 || len(w.store.Read().Bill(w.bill).Rounds) != 1 {
		t.Error("the date asked early came up again")
	}
}

func TestDeleteRound(t *testing.T) {
	w := setup(t)
	remove := func(today string) *Bill {
		w.do(func(d *Data) error { return d.DeleteRound(w.bill, d.Bill(w.bill).Rounds[0].ID, today) })
		return w.store.Read().Bill(w.bill)
	}
	early := func() {
		if err := w.m.Now(t.Context(), w.bill, time.Date(2026, 12, 25, 11, 0, 0, 0, time.UTC)); err != nil {
			t.Fatal(err)
		}
	}
	early()
	if b := remove("2026-12-25"); b.Next != "2027-01-01" {
		t.Errorf("January is lost: %s", b.Next)
	}
	// With January and February both asked early, January comes back first.
	early()
	w.pay(0, "B", true)
	w.pay(0, "C", true)
	early()
	if b := remove("2026-12-25"); b.Next != "2027-01-01" {
		t.Errorf("January is lost: %s", b.Next)
	}
	if w.at("2027-01-01 10:00") != 1 || w.store.Read().Bill(w.bill).Next != "2027-03-01" {
		t.Errorf("February is asked twice: %s", w.store.Read().Bill(w.bill).Next)
	}
	if r := w.store.Read().Bill(w.bill).Rounds; len(r) != 2 || r[0].Date != "2027-01-01" {
		t.Errorf("out of order: %+v", r)
	}
	w = setup(t)
	w.at("2027-01-01 10:00")
	if b := remove("2027-01-01"); b.Next != "2027-02-01" {
		t.Errorf("a date that came up is asked again: %s", b.Next)
	}
}

func TestDowntimeOpensEveryRound(t *testing.T) {
	w := setup(t)
	if w.at("2027-03-05 12:00") != 1 || len(w.store.Read().Bill(w.bill).Rounds) != 3 {
		t.Error("rounds are missing")
	}
	if next := w.store.Read().Bill(w.bill).Next; next != "2027-04-01" {
		t.Error(next)
	}
}

func TestPause(t *testing.T) {
	w := setup(t)
	w.at("2027-01-01 10:00")
	s := w.settings()
	s.Paused = true
	w.do(func(d *Data) error { return d.EditBill(w.bill, s, "2027-01-02", false) })
	if w.at("2027-02-02 10:00") != 0 {
		t.Error("a paused bill reminds")
	}
	s.Paused = false
	w.do(func(d *Data) error { return d.EditBill(w.bill, s, "2027-02-15", false) })
	if b := w.store.Read().Bill(w.bill); b.Next != "2027-03-01" || len(b.Rounds) != 1 {
		t.Errorf("the pause is billed: %s, %d rounds", b.Next, len(b.Rounds))
	}
}

func TestEdit(t *testing.T) {
	w := setup(t)
	w.at("2027-01-01 10:00")
	w.pay(0, "B", true)
	s := w.settings()
	s.Shares = []Share{{Person: w.ids["C"], Amount: 1500}}
	w.do(func(d *Data) error { return d.EditBill(w.bill, s, "2027-01-01", false) })
	b := w.store.Read().Bill(w.bill)
	if b.Next != "2027-02-01" || len(b.Rounds[0].Dues) != 3 {
		t.Errorf("%+v", b)
	}
	w.do(func(d *Data) error { return d.EditBill(w.bill, s, "2027-01-01", true) })
	dues := w.store.Read().Bill(w.bill).Rounds[0].Dues
	if len(dues) != 2 || dues[0].Amount != 1500 || dues[1].Person != w.ids["B"] || dues[1].Amount != 1000 || !dues[1].Paid {
		t.Errorf("what was paid changed: %+v", dues)
	}
	// Changing the time the same day doesn't bill the day twice.
	s.Schedule.At = "18:00"
	w.do(func(d *Data) error { return d.EditBill(w.bill, s, "2027-01-01", false) })
	if next := w.store.Read().Bill(w.bill).Next; next != "2027-02-01" {
		t.Error(next)
	}
}

func TestTimeOfDayKeepsTheDates(t *testing.T) {
	w := setup(t)
	s := w.settings()
	s.Schedule.At = "18:00"
	next := func(today string) string {
		w.do(func(d *Data) error { return d.EditBill(w.bill, s, today, false) })
		return w.store.Read().Bill(w.bill).Next
	}
	// January and February are asked early, then January is taken back.
	for range 2 {
		if err := w.m.Now(t.Context(), w.bill, time.Date(2026, 12, 25, 11, 0, 0, 0, time.UTC)); err != nil {
			t.Fatal(err)
		}
		n := len(w.store.Read().Bill(w.bill).Rounds) - 1
		w.pay(n, "B", true)
		w.pay(n, "C", true)
	}
	w.do(func(d *Data) error { return d.DeleteRound(w.bill, d.Bill(w.bill).Rounds[0].ID, "2026-12-25") })
	if got := next("2026-12-25"); got != "2027-01-01" {
		t.Errorf("January is lost: %s", got)
	}
	// A date that came up and was deleted is not asked again.
	w.at("2027-01-01 18:00")
	w.do(func(d *Data) error { return d.DeleteRound(w.bill, d.Bill(w.bill).Rounds[0].ID, "2027-01-01") })
	s.Schedule.At = "20:00"
	if got := next("2027-01-01"); got != "2027-03-01" {
		t.Error(got)
	}
}

func TestCurrencyOfWhatWasPaid(t *testing.T) {
	w := setup(t)
	w.at("2027-01-01 10:00")
	s := w.settings()
	edit := func(currency string) error {
		s.Currency = currency
		return w.store.Update(func(d *Data) error { return d.EditBill(w.bill, s, "2027-01-01", false) })
	}
	if err := edit("USD"); err != nil {
		t.Errorf("a mistake can't be corrected: %v", err)
	}
	w.pay(0, "B", true)
	if err := edit("EUR"); err == nil {
		t.Error("euros became dollars")
	}
	if err := edit("USD"); err != nil {
		t.Error(err)
	}
}

func TestWhoCanSayWhat(t *testing.T) {
	w := setup(t)
	w.at("2027-01-01 10:00")
	round := w.store.Read().Bill(w.bill).Rounds[0].ID
	set := func(by, who string, paid bool) error {
		return w.store.Update(func(d *Data) error { return d.SetPaid(w.bill, round, w.ids[who], paid, w.ids[by], time.Now()) })
	}
	claim := func(discord string) error {
		return w.store.Update(func(d *Data) error { return d.Claim(w.bill, round, discord, time.Now()) })
	}
	if err := set("B", "C", true); !errors.Is(err, ErrForbidden) {
		t.Errorf("B marked C as paid: %v", err)
	}
	for _, id := range []string{"", "999999999999999999", "100000000000000000"} { // nobody, a stranger, the payer
		if err := claim(id); !errors.Is(err, ErrStranger) {
			t.Errorf("%q clicked: %v", id, err)
		}
	}
	if err := claim("100000000000000001"); err != nil {
		t.Fatal(err)
	}
	if w.at("2027-01-02 10:00") != 1 {
		t.Fatal("no reminder for C")
	}
	w.expect("2027-01-01 C")
	if err := set("B", "B", false); !errors.Is(err, ErrForbidden) {
		t.Errorf("B took it back: %v", err)
	}
	if err := set("A", "B", false); err != nil {
		t.Fatal(err)
	}
	w.at("2027-01-03 10:00")
	w.expect("2027-01-01 B", "2027-01-01 C")
}

func TestBadInput(t *testing.T) {
	w := setup(t)
	for name, f := range map[string]func(*Settings){
		"no name":    func(s *Settings) { s.Name = " " },
		"channel":    func(s *Settings) { s.Channel = "../../guilds" },
		"nobody":     func(s *Settings) { s.Shares = nil },
		"twice":      func(s *Settings) { s.Shares = append(s.Shares, s.Shares[0]) },
		"negative":   func(s *Settings) { s.Shares[1].Amount = -1 },
		"stranger":   func(s *Settings) { s.Owners = []string{"x"} },
		"date":       func(s *Settings) { s.Schedule.Start = "2027-02-30" },
		"time":       func(s *Settings) { s.Schedule.At = "9:00" },
		"unit":       func(s *Settings) { s.Schedule.Unit = "day" },
		"past, once": func(s *Settings) { s.Schedule = Schedule{Start: "2026-01-01", At: "10:00"} },
	} {
		s := w.settings()
		f(&s)
		if err := w.store.Update(func(d *Data) error { _, err := d.AddBill(s, "2026-12-25"); return err }); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
	for name, p := range map[string]Person{"taken": {Name: "a"}, "discord": {Name: "D", Discord: "someone#1234"}, "same discord": {Name: "D", Discord: "100000000000000001"}, "account": {Name: "D", Account: "x"}} {
		if err := w.store.Update(func(d *Data) error { return d.SavePerson(p) }); err == nil {
			t.Errorf("person, %s: accepted", name)
		}
	}
	if err := w.store.Update(func(d *Data) error { return d.DeletePerson(w.ids["B"]) }); err == nil || !strings.Contains(err.Error(), "Hetzner") {
		t.Errorf("deleted someone who owes: %v", err)
	}
}

func TestFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "tally.json")
	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Update(func(d *Data) error { return d.SavePerson(Person{Name: "A"}) }); err != nil {
		t.Fatal(err)
	}
	if err := s.Update(func(d *Data) error { d.People = nil; return errors.New("no") }); err == nil || len(s.Read().People) != 1 {
		t.Error("a refused change stuck")
	}
	again, err := Open(path)
	if err != nil || len(again.Read().People) != 1 {
		t.Errorf("lost: %v", err)
	}
	if i, _ := os.Stat(path); i.Mode().Perm() != 0o600 {
		t.Error("the file is readable by others")
	}
	os.WriteFile(path, []byte("{broken"), 0o600)
	if _, err := Open(path); err == nil {
		t.Error("a broken file is taken for an empty one")
	}
}

func TestTotal(t *testing.T) {
	d := &Data{People: []Person{{ID: "a", Name: "A"}}}
	for total, ok := range map[int64]bool{0: true, 4590: true, -1: false, maxAmount*maxPeople + 1: false} {
		s := Settings{
			Name: "x", Currency: "EUR", Total: total, Shares: []Share{{Person: "a", Amount: 5}}, Owners: []string{"a"},
			Schedule: Schedule{Start: "2027-01-01", At: "10:00"},
		}
		if err := d.check(&s); (err == nil) != ok {
			t.Errorf("%d: %v", total, err)
		}
	}
}
