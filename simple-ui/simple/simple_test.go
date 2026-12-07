package simple

import "testing"

func TestNewConfigDefaultsAndValidation(t *testing.T) {
	if _, err := New(Config{Token: "abc"}); err == nil {
		t.Fatal("expected error when BaseURL is empty")
	}
	if _, err := New(Config{BaseURL: "http://127.0.0.1:1234"}); err == nil {
		t.Fatal("expected error when Token is empty")
	}

	app, err := New(Config{
		BaseURL:   " http://127.0.0.1:1234 ",
		Token:     " secret ",
		Width:     240,
		Height:    320,
		MinWidth:  400,
		MinHeight: 500,
	})
	if err != nil {
		t.Fatalf("New returned unexpected error: %v", err)
	}
	if app.cfg.BaseURL != "http://127.0.0.1:1234" || app.cfg.Token != "secret" {
		t.Fatalf("unexpected normalized credentials: %+v", app.cfg)
	}
	if app.cfg.Title != defaultTitle {
		t.Fatalf("expected default title %q, got %q", defaultTitle, app.cfg.Title)
	}
	if app.cfg.MinWidth != 240 || app.cfg.MinHeight != 320 {
		t.Fatalf("expected min bounds clamped to size, got %dx%d", app.cfg.MinWidth, app.cfg.MinHeight)
	}
}
