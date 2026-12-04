//go:build linux && !server

package backend

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	ytm "github.com/dlcuy22/ytm-go"
)

func TestVideoHTTPProxyLinuxLoopback(t *testing.T) {
	const payload = "0123456789abcdef"

	mediaSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		s, e, _, _, ok := parseByteRange(r.Header.Get("Range"), int64(len(payload)))
		if !ok {
			w.WriteHeader(http.StatusRequestedRangeNotSatisfiable)
			return
		}
		w.Header().Set("Content-Type", "video/mp4")
		w.WriteHeader(http.StatusPartialContent)
		_, _ = w.Write([]byte(payload[s : e+1]))
	}))
	defer mediaSrv.Close()

	svc := &PlayerService{
		ytmProv: &ytmProvider{
			http: mediaSrv.Client(),
			resolveVideo: func(_ context.Context, songID string, _ ytm.StreamOptions) (*ytm.Streams, error) {
				return &ytm.Streams{
					VideoID: songID,
					VideoFormats: []ytm.VideoFormat{{
						Itag:          135,
						MimeType:      `video/mp4; codecs="avc1.4D401E"`,
						Codec:         "avc1",
						Height:        480,
						ContentLength: int64(len(payload)),
						URL:           mediaSrv.URL + "/stream",
					}},
				}, nil
			},
		},
	}

	svc.startVideoHTTPProxy()
	defer svc.stopVideoHTTPProxy()

	base := svc.VideoBaseURL()
	if !strings.HasPrefix(base, "http://127.0.0.1:") {
		t.Fatalf("VideoBaseURL = %q, want http://127.0.0.1:<port>/<token>", base)
	}

	client := mediaSrv.Client()

	// Wrong or missing token is rejected.
	hostRoot := base[:strings.LastIndex(base, "/")]
	respBad, err := client.Get(hostRoot + "/wrongtoken/video/ytm:BFSmN6fQ_04?q=480p")
	if err != nil {
		t.Fatalf("bad token get: %v", err)
	}
	respBad.Body.Close()
	if respBad.StatusCode != http.StatusNotFound {
		t.Fatalf("bad token status = %d, want 404", respBad.StatusCode)
	}

	// Valid tokenized request streams full open-ended response over HTTP.
	resp, err := client.Get(base + "/video/ytm%3ABFSmN6fQ_04?q=480p")
	if err != nil {
		t.Fatalf("valid token get: %v", err)
	}
	body, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status = %d, want 200", resp.StatusCode)
	}
	if string(body) != payload {
		t.Fatalf("body = %q, want %q", string(body), payload)
	}

	// Range request returns 206 Partial Content.
	reqRange, _ := http.NewRequest(http.MethodGet, base+"/video/ytm%3ABFSmN6fQ_04?q=480p", nil)
	reqRange.Header.Set("Range", "bytes=4-")
	respRange, err := client.Do(reqRange)
	if err != nil {
		t.Fatalf("range get: %v", err)
	}
	rangeBody, _ := io.ReadAll(respRange.Body)
	respRange.Body.Close()
	if respRange.StatusCode != http.StatusPartialContent {
		t.Fatalf("range status = %d, want 206", respRange.StatusCode)
	}
	if respRange.Header.Get("Content-Range") != "bytes 4-15/16" {
		t.Fatalf("Content-Range = %q, want bytes 4-15/16", respRange.Header.Get("Content-Range"))
	}
	if string(rangeBody) != payload[4:] {
		t.Fatalf("range body = %q, want %q", string(rangeBody), payload[4:])
	}

	// Non-GET/HEAD method is rejected.
	respPost, err := client.Post(base+"/video/ytm%3ABFSmN6fQ_04", "text/plain", nil)
	if err != nil {
		t.Fatalf("post: %v", err)
	}
	respPost.Body.Close()
	if respPost.StatusCode != http.StatusMethodNotAllowed {
		t.Fatalf("post status = %d, want 405", respPost.StatusCode)
	}

	svc.stopVideoHTTPProxy()
	if got := svc.VideoBaseURL(); got != "" {
		t.Fatalf("VideoBaseURL after stop = %q, want empty", got)
	}
}
