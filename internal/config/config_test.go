package config

import (
	"strings"
	"testing"
)

var complete = map[string]string{
	"PUBLIC_URL": "https://app.test/", "OIDC_ISSUER": "https://idp.test", "OIDC_CLIENT_ID": "id", "OIDC_CLIENT_SECRET": "s",
	"ADMIN_GROUP": "admins",
}

func load(change map[string]string) (Config, error) {
	return Load(func(name string) string {
		name = strings.TrimPrefix(name, "TALLY_")
		if v, ok := change[name]; ok {
			return v
		}
		return complete[name]
	})
}

func TestLoad(t *testing.T) {
	// Kubernetes sets PORT to this for a Service named tally.
	c, err := load(map[string]string{"PORT": "tcp://10.0.0.1:8080"})
	if err != nil || c.Port != "8080" || c.PublicURL != "https://app.test" {
		t.Errorf("%+v, %v", c, err)
	}
	for name := range complete {
		if _, err := load(map[string]string{name: ""}); err == nil || !strings.Contains(err.Error(), name) {
			t.Errorf("without %s: %v", name, err)
		}
	}
	if _, err := load(map[string]string{"PUBLIC_URL": "http://app.test"}); err == nil {
		t.Error("http is accepted")
	}
	if _, err := load(map[string]string{"TIMEZONE": "Paris"}); err == nil {
		t.Error("an unknown time zone is accepted")
	}
}
