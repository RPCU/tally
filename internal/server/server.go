// Package server is the HTTP side: the page, the sign-in and the JSON API.
package server

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"html/template"
	"io"
	"io/fs"
	"log/slog"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/RPCU/tally/internal/auth"
	"github.com/RPCU/tally/internal/bill"
	"github.com/RPCU/tally/internal/config"
	"github.com/RPCU/tally/web"
)

// Server serves the app.
type Server struct {
	cfg    config.Config
	log    *slog.Logger
	store  *bill.Store
	chat   Chat
	remind *bill.Reminders
	auth   *auth.Auth // nil in demo mode
	assets map[string]asset
	notice *template.Template
}

type asset struct {
	body []byte
	etag string
}

type userKey struct{}

// Chat is where the reminders go.
type Chat interface {
	bill.Sender
	// Refresh brings the last message about a bill in line with it.
	Refresh(bill string)
	Status() ChatStatus
}

// ChatStatus says whether reminders can go out, and where to.
type ChatStatus struct {
	// Configured is false without a bot token.
	Configured bool      `json:"configured"`
	Connected  bool      `json:"connected"`
	Invite     string    `json:"invite"`
	Channels   []Channel `json:"channels"`
}

// Channel is one the bot can see.
type Channel struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

// New prepares the server. a may be nil only in demo mode.
func New(cfg config.Config, log *slog.Logger, store *bill.Store, chat Chat, remind *bill.Reminders, a *auth.Auth) (*Server, error) {
	if a == nil && !cfg.Demo {
		return nil, errors.New("sign-in is required outside demo mode")
	}
	s := &Server{cfg: cfg, log: log, store: store, chat: chat, remind: remind, auth: a, assets: map[string]asset{}}
	err := fs.WalkDir(web.FS, "static", func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		b, err := web.FS.ReadFile(p)
		sum := sha256.Sum256(b)
		s.assets[strings.TrimPrefix(p, "static/")] = asset{b, `"` + hex.EncodeToString(sum[:8]) + `"`}
		return err
	})
	if err != nil {
		return nil, err
	}
	s.notice, err = template.ParseFS(web.FS, "notice.html")
	return s, err
}

// Handler returns the routes.
func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) { io.WriteString(w, "ok\n") })
	mux.HandleFunc("GET /static/{file}", func(w http.ResponseWriter, r *http.Request) { s.asset(w, r, r.PathValue("file")) })
	mux.HandleFunc("GET /auth/login", s.login)
	mux.HandleFunc("GET /auth/callback", s.callback)
	mux.HandleFunc("GET /auth/signed-out", s.signedOut)
	mux.HandleFunc("POST /auth/logout", s.logout)

	mux.HandleFunc("GET /{$}", s.private(func(w http.ResponseWriter, r *http.Request) { s.asset(w, r, "index.html") }))
	mux.HandleFunc("GET /api/state", s.private(s.state))
	mux.HandleFunc("PUT /api/bills/{bill}/rounds/{round}/paid/{person}", s.private(s.setPaid))
	mux.HandleFunc("POST /api/bills/{bill}/remind", s.private(s.remindNow))

	mux.HandleFunc("POST /api/people", s.admin(s.savePerson))
	mux.HandleFunc("PUT /api/people/{person}", s.admin(s.savePerson))
	mux.HandleFunc("DELETE /api/people/{person}", s.admin(s.deletePerson))
	mux.HandleFunc("POST /api/bills", s.admin(s.addBill))
	mux.HandleFunc("PUT /api/bills/{bill}", s.admin(s.editBill))
	mux.HandleFunc("DELETE /api/bills/{bill}", s.admin(s.deleteBill))
	mux.HandleFunc("POST /api/bills/{bill}/test", s.admin(s.test))
	mux.HandleFunc("DELETE /api/bills/{bill}/rounds/{round}", s.admin(s.deleteRound))

	// Refuses writes coming from another site, on top of the SameSite cookie.
	return headers(http.NewCrossOriginProtection().Handler(mux))
}

func headers(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("Content-Security-Policy", "default-src 'none'; script-src 'self'; style-src 'self'; connect-src 'self'; "+
			"img-src 'self'; form-action 'self'; base-uri 'none'; frame-ancestors 'none'")
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("Referrer-Policy", "no-referrer")
		h.Set("Cross-Origin-Opener-Policy", "same-origin")
		h.Set("Cross-Origin-Resource-Policy", "same-origin")
		h.Set("Cache-Control", "no-store")
		if r.TLS != nil || r.Header.Get("X-Forwarded-Proto") == "https" {
			h.Set("Strict-Transport-Security", "max-age=31536000")
		}
		next.ServeHTTP(w, r)
	})
}

func (s *Server) asset(w http.ResponseWriter, r *http.Request, name string) {
	a, ok := s.assets[name]
	if !ok || (name == "index.html" && r.URL.Path != "/") {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("ETag", a.etag)
	http.ServeContent(w, r, name, time.Time{}, bytes.NewReader(a.body))
}

// private lets only signed-in people through.
func (s *Server) private(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if s.auth == nil {
			next(w, r.WithContext(context.WithValue(r.Context(), userKey{}, auth.User{Subject: "demo", Name: "Demo", Admin: true})))
			return
		}
		u, ok := s.auth.User(r)
		switch {
		case ok:
			next(w, r.WithContext(context.WithValue(r.Context(), userKey{}, u)))
		case r.URL.Path == "/":
			http.Redirect(w, r, "/auth/login", http.StatusFound)
		default:
			fail(w, http.StatusUnauthorized, "Your session ended. Sign in again.")
		}
	}
}

// admin lets only the admin group through.
func (s *Server) admin(next http.HandlerFunc) http.HandlerFunc {
	return s.private(func(w http.ResponseWriter, r *http.Request) {
		if !user(r).Admin {
			fail(w, http.StatusForbidden, "Only admins can change this.")
			return
		}
		next(w, r)
	})
}

type notice struct {
	Title, Text, Button string
}

func (s *Server) showNotice(w http.ResponseWriter, code int, n notice) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(code)
	if err := s.notice.Execute(w, n); err != nil {
		s.log.Warn("render page", "error", err)
	}
}

func (s *Server) login(w http.ResponseWriter, r *http.Request) {
	if s.auth == nil {
		http.Redirect(w, r, "/", http.StatusFound)
		return
	}
	if err := s.auth.Login(w, r); err != nil {
		s.log.Warn("start sign-in", "error", err)
		s.showNotice(w, http.StatusBadGateway, notice{"Sign-in is unavailable", "The RPCU login server did not answer. Try again in a minute.", "Try again"})
	}
}

func (s *Server) callback(w http.ResponseWriter, r *http.Request) {
	if s.auth == nil {
		http.Redirect(w, r, "/", http.StatusFound)
		return
	}
	u, err := s.auth.Callback(w, r)
	if err != nil {
		s.log.Warn("sign-in failed", "reason", err)
		s.showNotice(w, http.StatusBadRequest, notice{"Sign-in didn't finish", "It took too long or was started in another tab.", "Sign in again"})
		return
	}
	s.log.Info("signed in", "user", u.Subject, "admin", u.Admin)
	err = s.store.Update(func(d *bill.Data) error {
		d.SignedIn(bill.Account{Subject: u.Subject, Name: u.Name, Username: u.Username, Seen: time.Now().UTC().Truncate(time.Second)})
		return nil
	})
	if err != nil {
		s.log.Warn("remember the account", "error", err)
	}
	http.Redirect(w, r, "/", http.StatusFound)
}

func (s *Server) logout(w http.ResponseWriter, r *http.Request) {
	if s.auth != nil {
		s.auth.Logout(w, r)
	}
	http.Redirect(w, r, "/auth/signed-out", http.StatusSeeOther)
}

func (s *Server) signedOut(w http.ResponseWriter, _ *http.Request) {
	s.showNotice(w, http.StatusOK, notice{"You're signed out", "See you next time.", "Sign in"})
}

func reply(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	json.NewEncoder(w).Encode(v)
}

func fail(w http.ResponseWriter, code int, msg string) {
	reply(w, code, map[string]string{"error": msg})
}

func user(r *http.Request) auth.User {
	u, _ := r.Context().Value(userKey{}).(auth.User)
	return u
}

func (s *Server) today() string { return time.Now().In(s.cfg.Location).Format(time.DateOnly) }

func read(w http.ResponseWriter, r *http.Request, v any) bool {
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 64<<10))
	dec.DisallowUnknownFields()
	if err := dec.Decode(v); err != nil {
		fail(w, http.StatusBadRequest, "The page sent something unexpected. Reload it.")
		return false
	}
	return true
}

// change applies f, records who did it and answers with the new state.
func (s *Server) change(w http.ResponseWriter, r *http.Request, action string, f func(*bill.Data) error) bool {
	err := s.store.Update(f)
	var save *bill.SaveError
	switch {
	case err == nil:
		s.log.Info("audit", "action", action, "user", user(r).Subject, "path", r.URL.Path)
		s.state(w, r)
	case errors.Is(err, bill.ErrNotFound):
		fail(w, http.StatusNotFound, err.Error())
	case errors.Is(err, bill.ErrForbidden):
		fail(w, http.StatusForbidden, err.Error())
	case errors.As(err, &save):
		s.log.Warn(action, "error", err)
		fail(w, http.StatusInternalServerError, "Could not save. The app's logs have the details.")
	default:
		fail(w, http.StatusBadRequest, err.Error())
	}
	return err == nil
}

// changeRound is change for what a reminder says: the one on Discord follows.
func (s *Server) changeRound(w http.ResponseWriter, r *http.Request, action string, f func(*bill.Data) error) {
	if s.change(w, r, action, f) {
		go s.chat.Refresh(r.PathValue("bill"))
	}
}

type billView struct {
	bill.Bill
	// Owner is true for the owners of the bill.
	Owner bool `json:"owner"`
}

// state is everything the page shows. People who aren't admins only get the
// bills they are part of.
func (s *Server) state(w http.ResponseWriter, r *http.Request) {
	u, d := user(r), s.store.Read()
	me := ""
	if p := d.ByAccount(u.Subject); p != nil {
		me = p.ID
	}
	names := map[string]string{}
	bills := []billView{}
	for _, b := range d.Bills {
		if !u.Admin && (me == "" || !b.Involves(me)) {
			continue
		}
		v := billView{Bill: b, Owner: me != "" && slices.Contains(b.Owners, me)}
		if !u.Admin {
			v.Problem = ""
		}
		bills = append(bills, v)
		for _, p := range d.People {
			if b.Involves(p.ID) {
				names[p.ID] = p.Name
			}
		}
		// Someone taken off the owners can still be the one who confirmed.
		for _, o := range b.Rounds {
			for _, due := range o.Dues {
				if p := d.Person(due.By); p != nil {
					names[p.ID] = p.Name
				}
			}
		}
	}
	out := map[string]any{
		"me":    map[string]any{"name": u.Name, "admin": u.Admin, "person": me},
		"demo":  s.cfg.Demo,
		"today": s.today(), "timezone": s.cfg.Location.String(),
		"names": names, "bills": bills,
	}
	if u.Admin {
		out["people"], out["accounts"], out["currencies"] = d.People, d.Accounts, bill.Currencies
		out["discord"] = s.chat.Status()
	}
	reply(w, http.StatusOK, out)
}

func (s *Server) setPaid(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Paid *bool `json:"paid"`
	}
	if !read(w, r, &in) {
		return
	}
	if in.Paid == nil {
		fail(w, http.StatusBadRequest, "Say whether it is paid.")
		return
	}
	s.changeRound(w, r, "set paid", func(d *bill.Data) error {
		p := d.ByAccount(user(r).Subject)
		b := d.Bill(r.PathValue("bill"))
		if b == nil || (!user(r).Admin && (p == nil || !b.Involves(p.ID))) {
			return bill.ErrNotFound
		}
		if p == nil {
			return bill.ErrForbidden
		}
		return d.SetPaid(b.ID, r.PathValue("round"), r.PathValue("person"), *in.Paid, p.ID, time.Now())
	})
}

// remindNow is for admins and the bill's owners.
func (s *Server) remindNow(w http.ResponseWriter, r *http.Request) {
	u, d := user(r), s.store.Read()
	b, p := d.Bill(r.PathValue("bill")), d.ByAccount(u.Subject)
	if b == nil || (!u.Admin && (p == nil || !b.Involves(p.ID))) {
		fail(w, http.StatusNotFound, bill.ErrNotFound.Error())
		return
	}
	if !u.Admin && !slices.Contains(b.Owners, p.ID) {
		fail(w, http.StatusForbidden, bill.ErrForbidden.Error())
		return
	}
	err := s.remind.Now(r.Context(), b.ID, time.Now())
	var send *bill.SendError
	var save *bill.SaveError
	switch {
	case err == nil:
		s.log.Info("audit", "action", "remind now", "user", u.Subject, "bill", b.ID)
		s.state(w, r)
	case errors.As(err, &send):
		s.log.Warn("remind now", "bill", b.ID, "error", err)
		fail(w, http.StatusBadGateway, err.Error())
	case errors.As(err, &save):
		s.log.Warn("remind now", "bill", b.ID, "error", err)
		fail(w, http.StatusInternalServerError, "Could not save. The app's logs have the details.")
	default:
		fail(w, http.StatusBadRequest, err.Error())
	}
}

func (s *Server) savePerson(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Name    string `json:"name"`
		Discord string `json:"discord"`
		Account string `json:"account"`
	}
	if read(w, r, &in) {
		s.change(w, r, "save person", func(d *bill.Data) error {
			return d.SavePerson(bill.Person{ID: r.PathValue("person"), Name: in.Name, Discord: in.Discord, Account: in.Account})
		})
	}
}

func (s *Server) deletePerson(w http.ResponseWriter, r *http.Request) {
	s.change(w, r, "delete person", func(d *bill.Data) error { return d.DeletePerson(r.PathValue("person")) })
}

func (s *Server) addBill(w http.ResponseWriter, r *http.Request) {
	var in bill.Settings
	if read(w, r, &in) {
		s.change(w, r, "add bill", func(d *bill.Data) error {
			_, err := d.AddBill(in, s.today())
			return err
		})
	}
}

func (s *Server) editBill(w http.ResponseWriter, r *http.Request) {
	var in struct {
		bill.Settings
		// Current applies the change to the round being paid too.
		Current bool `json:"current"`
	}
	if read(w, r, &in) {
		s.changeRound(w, r, "edit bill", func(d *bill.Data) error { return d.EditBill(r.PathValue("bill"), in.Settings, s.today(), in.Current) })
	}
}

func (s *Server) deleteBill(w http.ResponseWriter, r *http.Request) {
	s.change(w, r, "delete bill", func(d *bill.Data) error { return d.DeleteBill(r.PathValue("bill")) })
}

func (s *Server) deleteRound(w http.ResponseWriter, r *http.Request) {
	s.changeRound(w, r, "delete round", func(d *bill.Data) error { return d.DeleteRound(r.PathValue("bill"), r.PathValue("round"), s.today()) })
}

// test sends a message that tags nobody.
func (s *Server) test(w http.ResponseWriter, r *http.Request) {
	b := s.store.Read().Bill(r.PathValue("bill"))
	switch {
	case b == nil:
		fail(w, http.StatusNotFound, bill.ErrNotFound.Error())
		return
	case b.Channel == "":
		fail(w, http.StatusBadRequest, "This bill has no Discord channel yet.")
		return
	}
	if _, err := s.chat.Send(r.Context(), bill.Reminder{Channel: b.Channel, Bill: b.Name, Test: true}); err != nil {
		s.log.Warn("test message", "bill", b.ID, "error", err)
		fail(w, http.StatusBadGateway, "Not sent: "+err.Error()+".")
		return
	}
	s.log.Info("audit", "action", "test message", "user", user(r).Subject, "bill", b.ID)
	reply(w, http.StatusOK, map[string]bool{"sent": true})
}
