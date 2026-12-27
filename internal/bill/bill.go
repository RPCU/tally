// Package bill holds the bills: who owes what, when it comes up and who paid.
package bill

import (
	"crypto/rand"
	"errors"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode/utf8"
)

const (
	maxPeople   = 50
	maxAmount   = 100_000_000
	maxAccounts = 500
)

// Currencies all have cents.
var Currencies = []string{"EUR", "USD", "GBP", "CHF", "CAD"}

var discordID = regexp.MustCompile(`^\d{15,21}$`)

// Errors the server turns into HTTP statuses. Any other error of this package
// is meant for the user.
var (
	ErrNotFound = errors.New("That no longer exists. Reload the page.")
	// ErrStranger answers a click by someone the bill doesn't concern.
	ErrStranger  = errors.New("You have nothing to pay here. If you do, ask an admin to add your Discord ID to Tally.")
	ErrForbidden = errors.New("Only the owners of this bill can do that.")
)

// Data is everything the app stores.
type Data struct {
	People   []Person  `json:"people"`
	Accounts []Account `json:"accounts"`
	Bills    []Bill    `json:"bills"`
}

// Person takes part in bills, with or without an account.
type Person struct {
	ID      string `json:"id"`
	Name    string `json:"name"`
	Discord string `json:"discord"`
	// Account is the Subject of the account this person signs in with.
	Account string `json:"account"`
}

// Account is someone who signed in at least once.
type Account struct {
	Subject  string    `json:"subject"`
	Name     string    `json:"name"`
	Username string    `json:"username"`
	Seen     time.Time `json:"seen"`
}

// Share is what one person owes each time. Amounts are in cents.
type Share struct {
	Person string `json:"person"`
	Amount int64  `json:"amount"`
	// Payer pays the bill itself: never asked for money.
	Payer bool `json:"payer"`
}

// Due is a Share in a round.
type Due struct {
	Share
	Paid bool      `json:"paid"`
	By   string    `json:"by,omitempty"`
	At   time.Time `json:"at,omitzero"`
}

func (d Due) missing() bool { return !d.Payer && !d.Paid && d.Amount > 0 }

// Round is one occurrence of a bill.
type Round struct {
	ID   string `json:"id"`
	Date string `json:"date"`
	Dues []Due  `json:"dues"`
}

// Open means someone still has to pay.
func (r Round) Open() bool { return slices.ContainsFunc(r.Dues, Due.missing) }

// started means someone already paid.
func (r Round) started() bool { return slices.ContainsFunc(r.Dues, func(d Due) bool { return d.Paid }) }

// Settings is the part of a bill admins edit.
type Settings struct {
	Name     string `json:"name"`
	Note     string `json:"note"`
	Currency string `json:"currency"`
	// Channel is the Discord channel the reminders go to; empty sends none.
	Channel string `json:"channel"`
	// Total is what the bill costs, to split again when people change. 0: unknown.
	Total  int64   `json:"total"`
	Shares []Share `json:"shares"`
	// Owners are the only people who can mark others as paid, and undo it.
	Owners   []string `json:"owners"`
	Schedule Schedule `json:"schedule"`
	Paused   bool     `json:"paused"`
}

// Message is where a reminder is on Discord.
type Message struct {
	Channel string `json:"channel"`
	ID      string `json:"id"`
}

// Bill is a bill and its history, oldest round first.
type Bill struct {
	ID string `json:"id"`
	Settings
	Next     string  `json:"next"`
	Rounds   []Round `json:"rounds"`
	LastSent string  `json:"lastSent"`
	// Message is the last reminder, to keep it up to date.
	Message Message `json:"message,omitzero"`
	// Problem is why the last message didn't go out.
	Problem string    `json:"problem"`
	Retry   time.Time `json:"retry,omitzero"`
}

func newID() string { return strings.ToLower(rand.Text()) }

func clean(s string, limit int) (string, bool) {
	s = strings.TrimSpace(s)
	return s, utf8.ValidString(s) && utf8.RuneCountInString(s) <= limit
}

// Person returns the person with that ID.
func (d *Data) Person(id string) *Person {
	i := slices.IndexFunc(d.People, func(p Person) bool { return p.ID == id })
	if i < 0 {
		return nil
	}
	return &d.People[i]
}

// ByAccount returns the person an account belongs to.
func (d *Data) ByAccount(subject string) *Person {
	i := slices.IndexFunc(d.People, func(p Person) bool { return subject != "" && p.Account == subject })
	if i < 0 {
		return nil
	}
	return &d.People[i]
}

// Bill returns the bill with that ID.
func (d *Data) Bill(id string) *Bill {
	i := slices.IndexFunc(d.Bills, func(b Bill) bool { return b.ID == id })
	if i < 0 {
		return nil
	}
	return &d.Bills[i]
}

// SignedIn remembers an account, so that an admin can link it to a person.
func (d *Data) SignedIn(a Account) {
	i := slices.IndexFunc(d.Accounts, func(o Account) bool { return o.Subject == a.Subject })
	switch {
	case i >= 0:
		d.Accounts[i] = a
	case len(d.Accounts) < maxAccounts:
		d.Accounts = append(d.Accounts, a)
	}
}

// SavePerson adds a person, or changes the one with p.ID.
func (d *Data) SavePerson(p Person) error {
	var ok bool
	if p.Name, ok = clean(p.Name, 60); !ok || p.Name == "" {
		return errors.New("Give the person a name of 60 characters at most.")
	}
	if p.Discord = strings.TrimSpace(p.Discord); p.Discord != "" && !discordID.MatchString(p.Discord) {
		return errors.New("The Discord user ID is a long number. In Discord: turn on Developer Mode, right-click the person, Copy User ID.")
	}
	if p.Account != "" && !slices.ContainsFunc(d.Accounts, func(a Account) bool { return a.Subject == p.Account }) {
		return errors.New("That account never signed in here.")
	}
	for _, o := range d.People {
		if o.ID == p.ID {
			continue
		}
		if strings.EqualFold(o.Name, p.Name) {
			return errors.New("Someone already has that name.")
		}
		// A click on Discord has to mean one person.
		if p.Discord != "" && o.Discord == p.Discord {
			return errors.New("That Discord ID already belongs to " + o.Name + ".")
		}
		if p.Account != "" && o.Account == p.Account {
			return errors.New("That account already belongs to " + o.Name + ".")
		}
	}
	if p.ID == "" {
		p.ID = newID()
		d.People = append(d.People, p)
		return nil
	}
	old := d.Person(p.ID)
	if old == nil {
		return ErrNotFound
	}
	*old = p
	return nil
}

// DeletePerson removes someone no bill or history mentions.
func (d *Data) DeletePerson(id string) error {
	if d.Person(id) == nil {
		return ErrNotFound
	}
	for _, b := range d.Bills {
		used := slices.Contains(b.Owners, id) || slices.ContainsFunc(b.Shares, func(s Share) bool { return s.Person == id })
		for _, r := range b.Rounds {
			used = used || slices.ContainsFunc(r.Dues, func(s Due) bool { return s.Person == id })
		}
		if used {
			return errors.New("This person is on the bill " + b.Name + " or in its history.")
		}
	}
	d.People = slices.DeleteFunc(d.People, func(p Person) bool { return p.ID == id })
	return nil
}

func (d *Data) check(s *Settings) error {
	var ok bool
	if s.Name, ok = clean(s.Name, 80); !ok || s.Name == "" {
		return errors.New("Give the bill a name of 80 characters at most.")
	}
	if s.Note, ok = clean(s.Note, 500); !ok {
		return errors.New("The note is limited to 500 characters.")
	}
	if !slices.Contains(Currencies, s.Currency) {
		return errors.New("Choose a currency.")
	}
	if s.Channel != "" && !discordID.MatchString(s.Channel) {
		return errors.New("Choose a Discord channel.")
	}
	if s.Total < 0 || s.Total > maxAmount*maxPeople {
		return errors.New("Check the total.")
	}
	if len(s.Shares) == 0 || len(s.Shares) > maxPeople || len(s.Owners) > maxPeople {
		return errors.New("Add between 1 and 50 people.")
	}
	seen := map[string]bool{}
	for _, h := range s.Shares {
		if d.Person(h.Person) == nil || seen[h.Person] {
			return errors.New("Each person can be on the bill once.")
		}
		seen[h.Person] = true
		if h.Amount < 0 || h.Amount > maxAmount {
			return errors.New("Check the amounts.")
		}
	}
	if s.Owners == nil {
		s.Owners = []string{}
	}
	slices.Sort(s.Owners)
	s.Owners = slices.Compact(s.Owners)
	for _, id := range s.Owners {
		if d.Person(id) == nil {
			return ErrNotFound
		}
	}
	return s.Schedule.check()
}

// AddBill creates a bill. Dates before today are in the past, not owed.
func (d *Data) AddBill(s Settings, today string) (string, error) {
	if err := d.check(&s); err != nil {
		return "", err
	}
	b := Bill{ID: newID(), Settings: s, Next: s.Schedule.next(today), Rounds: []Round{}}
	if b.Next == "" {
		return "", errors.New("A bill that doesn't repeat needs a date that isn't past.")
	}
	d.Bills = append(d.Bills, b)
	return b.ID, nil
}

// EditBill changes a bill. With current, the latest round takes the new amounts too if someone still has to
// pay it; what was paid stays as it was.
func (d *Data) EditBill(id string, s Settings, today string, current bool) error {
	b := d.Bill(id)
	if b == nil {
		return ErrNotFound
	}
	if err := d.check(&s); err != nil {
		return err
	}
	// Amounts carry no currency of their own: what was paid would change.
	if s.Currency != b.Currency && slices.ContainsFunc(b.Rounds, Round.started) {
		return errors.New("Someone already paid this bill in " + b.Currency + ". Add a new bill for another currency.")
	}
	// Another time of day leaves the dates alone.
	dates := s.Schedule
	dates.At = b.Schedule.At
	if dates != b.Schedule || (b.Paused && !s.Paused) {
		from := today
		if n := len(b.Rounds); n > 0 && b.Rounds[n-1].Date >= today {
			from = dayAfter(b.Rounds[n-1].Date)
		}
		b.Next = s.Schedule.next(from)
	}
	if s.Channel != b.Channel {
		b.Problem, b.Retry = "", time.Time{}
	}
	b.Settings = s
	if n := len(b.Rounds); current && n > 0 && b.Rounds[n-1].Open() {
		r := &b.Rounds[n-1]
		dues := []Due{}
		for _, h := range s.Shares {
			i := slices.IndexFunc(r.Dues, func(o Due) bool { return o.Person == h.Person })
			if i >= 0 && r.Dues[i].Paid {
				dues = append(dues, r.Dues[i])
			} else {
				dues = append(dues, Due{Share: h})
			}
		}
		for _, o := range r.Dues {
			if o.Paid && !slices.ContainsFunc(dues, func(n Due) bool { return n.Person == o.Person }) {
				dues = append(dues, o)
			}
		}
		r.Dues = dues
	}
	return nil
}

// DeleteBill removes a bill and its history.
func (d *Data) DeleteBill(id string) error {
	if d.Bill(id) == nil {
		return ErrNotFound
	}
	d.Bills = slices.DeleteFunc(d.Bills, func(b Bill) bool { return b.ID == id })
	return nil
}

// DeleteRound removes one occurrence. One that was asked for early goes back
// on the schedule; the others are not asked for again.
func (d *Data) DeleteRound(id, round, today string) error {
	b := d.Bill(id)
	if b == nil {
		return ErrNotFound
	}
	i := slices.IndexFunc(b.Rounds, func(r Round) bool { return r.ID == round })
	if i < 0 {
		return ErrNotFound
	}
	early := b.Rounds[i].Date > today
	b.Rounds = slices.Delete(b.Rounds, i, i+1)
	if early {
		b.skipAsked(dayAfter(today))
	}
	return nil
}

// Involves says whether a person may see the bill.
func (b *Bill) Involves(person string) bool {
	in := func(s Share) bool { return s.Person == person }
	return slices.Contains(b.Owners, person) || slices.ContainsFunc(b.Shares, in) ||
		slices.ContainsFunc(b.Rounds, func(r Round) bool { return slices.ContainsFunc(r.Dues, func(o Due) bool { return in(o.Share) }) })
}

// SetPaid records whether someone paid a round. Everyone can say they paid
// their own share; the rest is for the owners. Being an admin is not enough.
func (d *Data) SetPaid(id, round, person string, paid bool, by string, now time.Time) error {
	b := d.Bill(id)
	if b == nil || by == "" {
		return ErrNotFound
	}
	if !slices.Contains(b.Owners, by) && !(paid && by == person) {
		return ErrForbidden
	}
	for i := range b.Rounds {
		if b.Rounds[i].ID != round {
			continue
		}
		for j := range b.Rounds[i].Dues {
			o := &b.Rounds[i].Dues[j]
			if o.Person != person || o.Payer {
				continue
			}
			if o.Paid != paid {
				o.Paid, o.By, o.At = paid, by, now.UTC().Truncate(time.Second)
			}
			return nil
		}
	}
	return ErrNotFound
}

// Claim records that the owner of a Discord account says they paid a round.
func (d *Data) Claim(id, round, discord string, now time.Time) error {
	if d.Bill(id) == nil {
		return ErrNotFound
	}
	i := slices.IndexFunc(d.People, func(p Person) bool { return discord != "" && p.Discord == discord })
	if i < 0 {
		return ErrStranger
	}
	err := d.SetPaid(id, round, d.People[i].ID, true, d.People[i].ID, now)
	if errors.Is(err, ErrNotFound) {
		return ErrStranger
	}
	return err
}

// open starts the rounds that are due.
func (b *Bill) open(today, clock string) {
	for b.Next != "" && (b.Next < today || (b.Next == today && clock >= b.Schedule.At)) {
		b.openNext()
	}
}

// openNext starts the next round, whatever its date.
func (b *Bill) openNext() {
	dues := make([]Due, len(b.Shares))
	for i, s := range b.Shares {
		dues[i] = Due{Share: s}
	}
	b.Rounds = append(b.Rounds, Round{ID: newID(), Date: b.Next, Dues: dues})
	slices.SortStableFunc(b.Rounds, func(x, y Round) int { return strings.Compare(x.Date, y.Date) })
	if b.Schedule.Every == 0 {
		b.Next = ""
		return
	}
	b.skipAsked(dayAfter(b.Next))
}

// skipAsked sets Next to the first date from a day on that has no round yet.
func (b *Bill) skipAsked(from string) {
	b.Next = b.Schedule.next(from)
	for b.Next != "" && slices.ContainsFunc(b.Rounds, func(r Round) bool { return r.Date == b.Next }) {
		b.Next = b.Schedule.next(dayAfter(b.Next))
	}
}
