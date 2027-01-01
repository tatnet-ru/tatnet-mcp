package config

import "testing"

func TestListenFollowsPlatformPort(t *testing.T) {
	cases := []struct{ listen, port, want string }{
		{"", "", ":8080"},
		{"", "9123", ":9123"},
		{"127.0.0.1:7000", "9123", "127.0.0.1:7000"},
	}
	for _, c := range cases {
		t.Setenv("LISTEN", c.listen)
		t.Setenv("PORT", c.port)
		cfg, err := Load()
		if err != nil {
			t.Fatal(err)
		}
		if cfg.Listen != c.want {
			t.Errorf("LISTEN=%q PORT=%q → %q, want %q", c.listen, c.port, cfg.Listen, c.want)
		}
	}
}

func TestOAuthWithoutInternalSecretRefusesToStart(t *testing.T) {
	t.Setenv("OIDC_ISSUER", "https://auth.example")
	t.Setenv("MCP_INTERNAL_SECRET", "")
	if _, err := Load(); err == nil {
		t.Fatal("OAuth without the internal secret must fail at start, not on every call")
	}
}

func TestRegistrationEndpoint(t *testing.T) {
	t.Setenv("OIDC_ISSUER", "https://login.example")
	t.Setenv("MCP_INTERNAL_SECRET", "test")
	for _, s := range []string{"http://login.example/oauth2/register", "https://login.example/token", "https://user@login.example/oauth2/register", "https://login.example/oauth2/register?foo=bar"} {
		t.Setenv("OIDC_REGISTRATION_URL", s)
		if _, err := Load(); err == nil {
			t.Errorf("accepted %q", s)
		}
	}
	for _, s := range []string{"https://login.example/oauth2/register", "http://127.0.0.1:5001/oauth2/register"} {
		t.Setenv("OIDC_REGISTRATION_URL", s)
		if cfg, err := Load(); err != nil || cfg.RegistrationURL != s {
			t.Errorf("rejected %q", s)
		}
	}
}
