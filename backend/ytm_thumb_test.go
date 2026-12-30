package backend

import (
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"
)

// A video-category track lists only its feed thumbnails (hqdefault at best,
// letterboxed 480x360), while the host keeps larger stills the listing never
// mentions. thumbCandidates orders the walk with the large stills first and
// the listed URL last; song artwork and foreign URLs pass through untouched.
func TestThumbCandidates(t *testing.T) {
	cases := []struct {
		url  string
		want []string
	}{
		{
			"https://i.ytimg.com/vi/ARqP5ohiubY/hqdefault.jpg?sqp=x",
			[]string{
				"https://i.ytimg.com/vi/ARqP5ohiubY/maxresdefault.jpg",
				"https://i.ytimg.com/vi/ARqP5ohiubY/sddefault.jpg",
				"https://i.ytimg.com/vi/ARqP5ohiubY/hqdefault.jpg?sqp=x",
			},
		},
		{
			"https://i.ytimg.com/vi_webp/ARqP5ohiubY/mqdefault.webp?sqp=y",
			[]string{
				"https://i.ytimg.com/vi/ARqP5ohiubY/maxresdefault.jpg",
				"https://i.ytimg.com/vi/ARqP5ohiubY/sddefault.jpg",
				"https://i.ytimg.com/vi_webp/ARqP5ohiubY/mqdefault.webp?sqp=y",
			},
		},
		{
			"https://i.ytimg.com/vi/ARqP5ohiubY/hq720.jpg",
			[]string{
				"https://i.ytimg.com/vi/ARqP5ohiubY/maxresdefault.jpg",
				"https://i.ytimg.com/vi/ARqP5ohiubY/sddefault.jpg",
				"https://i.ytimg.com/vi/ARqP5ohiubY/hq720.jpg",
			},
		},
		{
			"https://i.ytimg.com/vi/ARqP5ohiubY/maxresdefault.jpg",
			[]string{"https://i.ytimg.com/vi/ARqP5ohiubY/maxresdefault.jpg"},
		},
		{
			"https://i.ytimg.com/vi/ARqP5ohiubY/sddefault.jpg",
			[]string{
				"https://i.ytimg.com/vi/ARqP5ohiubY/maxresdefault.jpg",
				"https://i.ytimg.com/vi/ARqP5ohiubY/sddefault.jpg",
			},
		},
		{
			"https://yt3.googleusercontent.com/jPyn9=w720-h720-l90-rj",
			[]string{"https://yt3.googleusercontent.com/jPyn9=w720-h720-l90-rj"},
		},
		{"", []string{""}},
	}
	for _, c := range cases {
		got := thumbCandidates(c.url)
		if len(got) != len(c.want) {
			t.Fatalf("thumbCandidates(%q) = %v, want %v", c.url, got, c.want)
		}
		for i := range c.want {
			if got[i] != c.want[i] {
				t.Fatalf("thumbCandidates(%q) = %v, want %v", c.url, got, c.want)
			}
		}
	}
}

// TestThumbForFallsThroughTheCandidates pins the walk itself: the first
// candidate that downloads wins, a missing large still (the 404 the host
// answers for videos without one) moves to the next, and the listed URL
// remains the floor.
func TestThumbForFallsThroughTheCandidates(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/vi/ARqP5ohiubY/maxresdefault.jpg":
			w.WriteHeader(http.StatusNotFound)
		case "/vi/ARqP5ohiubY/sddefault.jpg":
			_, _ = w.Write([]byte("sd-still"))
		case "/vi/EXxQmcbI-Bs/maxresdefault.jpg":
			_, _ = w.Write([]byte("maxres-still"))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	t.Cleanup(srv.Close)
	base := srv.URL + "/vi/"
	p := &ytmProvider{http: srv.Client()}

	if data := p.thumbFor(t.Context(), base+"ARqP5ohiubY/hqdefault.jpg"); string(data) != "sd-still" {
		t.Fatalf("thumb = %q, want the sddefault fallthrough", data)
	}
	if data := p.thumbFor(t.Context(), base+"EXxQmcbI-Bs/hqdefault.jpg"); string(data) != "maxres-still" {
		t.Fatalf("thumb = %q, want the maxresdirect hit", data)
	}
}

func TestThumbForRetriesTransientFailureAndSkips404(t *testing.T) {
	prev := ytmThumbRetryBackoff
	ytmThumbRetryBackoff = []time.Duration{time.Millisecond, time.Millisecond}
	t.Cleanup(func() { ytmThumbRetryBackoff = prev })

	var transientHits atomic.Int32
	var missingHits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/transient.jpg":
			if transientHits.Add(1) < 3 {
				w.WriteHeader(http.StatusServiceUnavailable)
				return
			}
			_, _ = w.Write([]byte("recovered"))
		case "/vi/ARqP5ohiubY/maxresdefault.jpg":
			missingHits.Add(1)
			w.WriteHeader(http.StatusNotFound)
		case "/vi/ARqP5ohiubY/sddefault.jpg":
			_, _ = w.Write([]byte("sd-fallback"))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	t.Cleanup(srv.Close)

	p := &ytmProvider{http: srv.Client()}

	if data := p.thumbFor(t.Context(), srv.URL+"/transient.jpg"); string(data) != "recovered" {
		t.Fatalf("transient thumb = %q, want recovered", data)
	}
	if transientHits.Load() != 3 {
		t.Fatalf("transientHits = %d, want 3", transientHits.Load())
	}

	if data := p.thumbFor(t.Context(), srv.URL+"/vi/ARqP5ohiubY/hqdefault.jpg"); string(data) != "sd-fallback" {
		t.Fatalf("404 fallthrough thumb = %q, want sd-fallback", data)
	}
	if missingHits.Load() != 1 {
		t.Fatalf("404 candidate should not retry, got %d hits", missingHits.Load())
	}
}

func TestSizedYTMThumbURL(t *testing.T) {
	cases := []struct {
		url    string
		edge   int
		want   string
		wantOK bool
	}{
		{
			"https://yt3.googleusercontent.com/abc=w720-h720-l90-rj",
			64,
			"https://yt3.googleusercontent.com/abc=w64-h64-l90-rj",
			true,
		},
		{
			"https://yt3.googleusercontent.com/abc=w120-h120-p-l90-rj",
			256,
			"https://yt3.googleusercontent.com/abc=w256-h256-p-l90-rj",
			true,
		},
		{
			"https://yt3.googleusercontent.com/abc=s1200",
			128,
			"https://yt3.googleusercontent.com/abc=s128",
			true,
		},
		{
			"https://i.ytimg.com/vi/RzXTe-QfWTw/hqdefault.jpg?sqp=abc",
			128,
			"https://i.ytimg.com/vi/RzXTe-QfWTw/mqdefault.jpg",
			true,
		},
		{
			"https://yt3.googleusercontent.com/abc=w720-h720-l90-rj",
			512,
			"https://yt3.googleusercontent.com/abc=w512-h512-l90-rj",
			true,
		},
		{
			"https://i.ytimg.com/vi/RzXTe-QfWTw/hqdefault.jpg?sqp=abc",
			512,
			"",
			false,
		},
		{
			"http://127.0.0.1:8080/thumb.png",
			128,
			"",
			false,
		},
	}
	for _, c := range cases {
		got, ok := sizedYTMThumbURL(c.url, c.edge)
		if ok != c.wantOK || got != c.want {
			t.Fatalf("sizedYTMThumbURL(%q, %d) = (%q, %v), want (%q, %v)", c.url, c.edge, got, ok, c.want, c.wantOK)
		}
	}
}
