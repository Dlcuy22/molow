package lyrics

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
)

func swapTranslateEndpoints(unison string, google [][2]string) func() {
	saved := translateEnd
	translateEnd.unison = unison
	translateEnd.google = google
	return func() { translateEnd = saved }
}

func TestTranslateLinesAutoUsesUnisonAndGoogleFallback(t *testing.T) {
	unisonSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Lines []string `json:"lines"`
			To    string   `json:"to"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			t.Fatal(err)
		}
		if req.To != "en" || len(req.Lines) != 2 {
			t.Fatalf("unexpected unison req: %+v", req)
		}
		_, _ = w.Write([]byte(`{"lines":[{"translation":"Blue sky","needsTranslation":true},{"translation":"","needsTranslation":true}]}`))
	}))
	defer unisonSrv.Close()

	googleSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`[[["Night wind",null,null,null]]]`))
	}))
	defer googleSrv.Close()

	restore := swapTranslateEndpoints(unisonSrv.URL, [][2]string{{googleSrv.URL, "gtx"}})
	defer restore()

	lines := []string{"青い空", "♪", "青い空", "夜の風"}
	got, err := TranslateLines(context.Background(), testClient(t), lines, "ja", "en", "auto")
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"Blue sky", "", "Blue sky", "Night wind"}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("got[%d] = %q, want %q", i, got[i], want[i])
		}
	}
}

func TestTranslateLinesSkipsSameLangLatin(t *testing.T) {
	called := false
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		called = true
	}))
	defer srv.Close()

	restore := swapTranslateEndpoints(srv.URL, [][2]string{{srv.URL, "gtx"}})
	defer restore()

	got, err := TranslateLines(context.Background(), testClient(t), []string{"Hello world"}, "en", "en", "auto")
	if err != nil {
		t.Fatal(err)
	}
	if called {
		t.Fatal("same-language Latin lines should not hit remote endpoints")
	}
	if len(got) != 1 || got[0] != "" {
		t.Fatalf("got = %+v, want empty", got)
	}
}

func TestTranslateLinesGoogleOnlyFallsBackAcrossEndpoints(t *testing.T) {
	bad := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusTooManyRequests)
	}))
	defer bad.Close()

	good := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`[[["First\n\n;\n\nSecond",null,null,null]]]`))
	}))
	defer good.Close()

	restore := swapTranslateEndpoints("", [][2]string{{bad.URL, "gtx"}, {good.URL, "dict-chrome-ex"}})
	defer restore()

	got, err := TranslateLines(context.Background(), testClient(t), []string{"一つ", "二つ"}, "ja", "en", "google")
	if err != nil {
		t.Fatal(err)
	}
	if got[0] != "First" || got[1] != "Second" {
		t.Fatalf("got = %+v", got)
	}
}
