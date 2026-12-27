package server

import (
	"context"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/RPCU/tally/internal/auth"
	"github.com/RPCU/tally/internal/bill"
	"github.com/RPCU/tally/internal/config"
)

type noChat struct{}

func (noChat) Send(context.Context, bill.Reminder) (string, error) { return "", nil }
func (noChat) Refresh(string)                                      {}
func (noChat) Status() ChatStatus                                  { return ChatStatus{} }

func TestOthersOnlySeeTheirBills(t *testing.T) {
	d := bill.Data{Accounts: []bill.Account{{Subject: "sam"}}}
	for _, p := range []bill.Person{{Name: "Sam", Account: "sam"}, {Name: "Robin", Discord: "100000000000000001"}} {
		if err := d.SavePerson(p); err != nil {
			t.Fatal(err)
		}
	}
	for i, name := range []string{"Shared", "Private"} {
		if _, err := d.AddBill(bill.Settings{
			Name: name, Currency: "EUR", Shares: []bill.Share{{Person: d.People[i].ID, Amount: 1}}, Schedule: bill.Schedule{Start: "2027-01-01", At: "10:00"},
		}, "2026-12-25"); err != nil {
			t.Fatal(err)
		}
	}
	s, err := New(config.Config{Demo: true, Location: time.UTC}, slog.New(slog.DiscardHandler), bill.Memory(d), noChat{}, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	as := func(subject string, h http.HandlerFunc) (int, string) {
		w := httptest.NewRecorder()
		r := httptest.NewRequest("GET", "/api/state", nil)
		h(w, r.WithContext(context.WithValue(r.Context(), userKey{}, auth.User{Subject: subject})))
		b, _ := io.ReadAll(w.Body)
		return w.Code, string(b)
	}
	_, sam := as("sam", s.state)
	if !strings.Contains(sam, "Shared") || strings.Contains(sam, "Private") || strings.Contains(sam, "Robin") || strings.Contains(sam, `"accounts"`) {
		t.Error(sam)
	}
	// Sam is on the bill but doesn't own it.
	for i, want := range []int{http.StatusForbidden, http.StatusNotFound} {
		if code, _ := as("sam", func(w http.ResponseWriter, r *http.Request) {
			r.SetPathValue("bill", d.Bills[i].ID)
			s.remindNow(w, r)
		}); code != want {
			t.Errorf("bill %d, remind: %d", i, code)
		}
	}
	if _, other := as("stranger", s.state); strings.Contains(other, "Shared") {
		t.Error(other)
	}
}
