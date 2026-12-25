package server_test

import (
	"encoding/json"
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
	"github.com/RPCU/tally/internal/demo"
	"github.com/RPCU/tally/internal/server"
)

func start(t *testing.T, demoMode bool) (*httptest.Server, *bill.Store) {
	t.Helper()
	log := slog.New(slog.DiscardHandler)
	cfg := config.Config{Demo: demoMode, Location: time.UTC, ClientSecret: "s", AdminGroup: "admins"}
	var a *auth.Auth
	if !demoMode {
		var err error
		if a, err = auth.New(cfg, log); err != nil {
			t.Fatal(err)
		}
	}
	store := demo.Store()
	s, err := server.New(cfg, log, store, demo.Chat{Log: log}, &bill.Reminders{Store: store, Sender: demo.Chat{Log: log}, Location: time.UTC, Log: log}, a)
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(s.Handler())
	t.Cleanup(srv.Close)
	return srv, store
}

func call(t *testing.T, srv *httptest.Server, method, path, body string, header ...string) (int, string) {
	t.Helper()
	req, _ := http.NewRequest(method, srv.URL+path, strings.NewReader(body))
	for i := 0; i+1 < len(header); i += 2 {
		req.Header.Set(header[i], header[i+1])
	}
	client := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	res, err := client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	b, _ := io.ReadAll(res.Body)
	return res.StatusCode, string(b)
}

var routes = [][2]string{
	{"GET", "/api/state"},
	{"PUT", "/api/bills/x/rounds/x/paid/x"},
	{"POST", "/api/people"},
	{"PUT", "/api/people/x"},
	{"DELETE", "/api/people/x"},
	{"POST", "/api/bills"},
	{"PUT", "/api/bills/x"},
	{"DELETE", "/api/bills/x"},
	{"POST", "/api/bills/x/test"},
	{"POST", "/api/bills/x/remind"},
	{"DELETE", "/api/bills/x/rounds/x"},
}

func TestSignInRequired(t *testing.T) {
	srv, _ := start(t, false)
	for _, r := range routes {
		if code, body := call(t, srv, r[0], r[1], "{}"); code != 401 || strings.Contains(body, "Hetzner") {
			t.Errorf("%v: %d %s", r, code, body)
		}
	}
	if code, _ := call(t, srv, "GET", "/", ""); code != 302 {
		t.Errorf("page: %d", code)
	}
	if code, _ := call(t, srv, "GET", "/static/index.html", ""); code != 404 {
		t.Errorf("index.html as an asset: %d", code)
	}
	if code, _ := call(t, srv, "GET", "/healthz", ""); code != 200 {
		t.Errorf("healthz: %d", code)
	}
	if _, err := server.New(config.Config{}, slog.New(slog.DiscardHandler), nil, nil, nil, nil); err == nil {
		t.Error("starts without sign-in")
	}
}

func TestAdminWork(t *testing.T) {
	srv, store := start(t, true)
	if code, _ := call(t, srv, "POST", "/api/people", `{"name":"Eve"}`, "Sec-Fetch-Site", "cross-site"); code != 403 {
		t.Errorf("another site can write: %d", code)
	}
	if code, _ := call(t, srv, "POST", "/api/people", `{"name":"Eve","id":"x"}`); code != 400 {
		t.Errorf("unknown field: %d", code)
	}
	if code, _ := call(t, srv, "POST", "/api/people", `{"name":"Eve"}`); code != 200 {
		t.Errorf("add: %d", code)
	}
	b := store.Read().Bills[0]
	open := b.Rounds[len(b.Rounds)-1]
	if code, body := call(t, srv, "POST", "/api/bills/"+b.ID+"/remind", ""); code != 200 || store.Read().Bills[0].LastSent == "" {
		t.Errorf("remind: %d %s", code, body)
	}
	if code, body := call(t, srv, "POST", "/api/bills/"+store.Read().Bills[1].ID+"/remind", ""); code != 400 {
		t.Errorf("remind without a channel: %d %s", code, body)
	}
	path := "/api/bills/" + b.ID + "/rounds/" + open.ID + "/paid/" + b.Shares[2].Person
	if code, body := call(t, srv, "PUT", path, `{"paid":true}`); code != 200 || store.Read().Bills[0].Rounds[len(b.Rounds)-1].Open() {
		t.Errorf("paid: %d %s", code, body)
	}
	if code, _ := call(t, srv, "PUT", path, `{}`); code != 400 {
		t.Errorf("neither paid nor not: %d", code)
	}
	// An admin who doesn't own the bill can't.
	second := store.Read().Bills[1]
	err := store.Update(func(d *bill.Data) error {
		d.Bills[1].Rounds = []bill.Round{{ID: "r", Date: "2027-01-01", Dues: []bill.Due{{Share: second.Shares[1]}}}}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if code, _ := call(t, srv, "PUT", "/api/bills/"+second.ID+"/rounds/r/paid/"+second.Shares[1].Person, `{"paid":true}`); code != 403 {
		t.Errorf("not an owner: %d", code)
	}
	if code, _ := call(t, srv, "DELETE", "/api/bills/"+b.ID, ""); code != 200 || len(store.Read().Bills) != 1 {
		t.Errorf("delete: %d", code)
	}
	code, body := call(t, srv, "GET", "/api/state", "")
	var state struct {
		People []bill.Person `json:"people"`
	}
	if json.Unmarshal([]byte(body), &state); code != 200 || len(state.People) != 5 {
		t.Errorf("%d %s", code, body)
	}
}
