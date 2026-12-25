// Package config reads the TALLY_* environment variables.
package config

import (
	"errors"
	"fmt"
	"net/url"
	"strings"
	"time"
	_ "time/tzdata" // the image has no time zone files
)

// Config is the validated configuration.
type Config struct {
	// Port is LISTEN_PORT: Kubernetes sets TALLY_PORT=tcp://… itself for a
	// Service named tally.
	Port string
	// Demo serves made-up bills from memory, without login or messages.
	Demo bool
	// DataFile holds everything.
	DataFile string
	// Location is the time zone of the schedules.
	Location *time.Location

	// PublicURL is the address users open, e.g. https://tally.example.
	PublicURL    string
	Issuer       string
	ClientID     string
	ClientSecret string
	// AdminGroup manages the people and the bills.
	AdminGroup string
	// DiscordToken is the bot's. Without it nothing is sent.
	DiscordToken string
}

// Load reads the configuration and reports every problem at once.
func Load(getenv func(string) string) (Config, error) {
	get := func(name, fallback string) string {
		if v := strings.TrimSpace(getenv("TALLY_" + name)); v != "" {
			return v
		}
		return fallback
	}
	c := Config{
		Port:         get("LISTEN_PORT", "8080"),
		Demo:         get("DEMO", "false") == "true",
		DataFile:     get("DATA_FILE", "/data/tally.json"),
		PublicURL:    strings.TrimRight(get("PUBLIC_URL", ""), "/"),
		Issuer:       strings.TrimRight(get("OIDC_ISSUER", ""), "/"),
		ClientID:     get("OIDC_CLIENT_ID", ""),
		ClientSecret: get("OIDC_CLIENT_SECRET", ""),
		AdminGroup:   get("ADMIN_GROUP", ""),
		DiscordToken: get("DISCORD_TOKEN", ""),
	}
	var errs []error
	var err error
	if c.Location, err = time.LoadLocation(get("TIMEZONE", "Europe/Paris")); err != nil {
		errs = append(errs, fmt.Errorf("TALLY_TIMEZONE: %w", err))
	}
	if c.Demo {
		return c, errors.Join(errs...)
	}
	for _, r := range []struct{ name, value string }{
		{"PUBLIC_URL", c.PublicURL},
		{"OIDC_ISSUER", c.Issuer},
		{"OIDC_CLIENT_ID", c.ClientID},
		{"OIDC_CLIENT_SECRET", c.ClientSecret},
		{"ADMIN_GROUP", c.AdminGroup},
	} {
		if r.value == "" {
			errs = append(errs, fmt.Errorf("TALLY_%s is required", r.name))
		}
	}
	for _, r := range []struct{ name, value string }{{"PUBLIC_URL", c.PublicURL}, {"OIDC_ISSUER", c.Issuer}} {
		if u, err := url.Parse(r.value); r.value != "" && (err != nil || u.Scheme != "https" || u.Host == "") {
			errs = append(errs, fmt.Errorf("TALLY_%s must be an https:// address", r.name))
		}
	}
	return c, errors.Join(errs...)
}
