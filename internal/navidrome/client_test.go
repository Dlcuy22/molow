package navidrome

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
)

func TestNormalizeServerURL(t *testing.T) {
	tests := []struct {
		in   string
		want string
		err  bool
	}{
		{"https://music.example.com/", "https://music.example.com", false},
		{"https://music.example.com/navidrome/rest", "https://music.example.com/navidrome", false},
		{"192.168.1.10:4533", "http://192.168.1.10:4533", false},
		{"", "", true},
		{"ftp://example.com", "", true},
	}
	for _, tc := range tests {
		got, err := NormalizeServerURL(tc.in)
		if (err != nil) != tc.err {
			t.Fatalf("NormalizeServerURL(%q) err=%v wantErr=%v", tc.in, err, tc.err)
		}
		if got != tc.want {
			t.Fatalf("NormalizeServerURL(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

func newTestServer(t *testing.T, handler func(method string, q map[string][]string, r *http.Request) (int, any)) (*httptest.Server, *Client) {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.HasPrefix(r.URL.Path, "/rest/") || !strings.HasSuffix(r.URL.Path, ".view") {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		method := strings.TrimSuffix(strings.TrimPrefix(r.URL.Path, "/rest/"), ".view")
		q := r.URL.Query()
		if q.Get("u") != "alice" || q.Get("t") == "" || q.Get("s") == "" || q.Get("f") != "json" {
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{
				"subsonic-response": map[string]any{
					"status": "failed",
					"error":  map[string]any{"code": 40, "message": "Wrong username or password"},
				},
			})
			return
		}
		code, payload := handler(method, q, r)
		if code != 0 && code != http.StatusOK {
			w.WriteHeader(code)
			return
		}
		if b, ok := payload.([]byte); ok {
			_, _ = w.Write(b)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"subsonic-response": payload})
	}))
	t.Cleanup(srv.Close)

	client, err := NewClient(Config{
		ServerURL: srv.URL,
		Username:  "alice",
		Password:  "secret",
	}, srv.Client())
	if err != nil {
		t.Fatalf("NewClient: %v", err)
	}

	return srv, client
}

func TestClientEndpoints(t *testing.T) {
	var starred bool
	_, c := newTestServer(t, func(method string, q map[string][]string, r *http.Request) (int, any) {
		switch method {
		case "ping":
			return 200, map[string]any{
				"status":        "ok",
				"version":       "1.16.1",
				"type":          "navidrome",
				"serverVersion": "0.64.0",
				"openSubsonic":  true,
			}
		case "getAlbumList2":
			return 200, map[string]any{
				"status": "ok",
				"albumList2": map[string]any{
					"album": []map[string]any{
						{"id": "al-1", "name": "Test Album", "artist": "Test Artist", "songCount": 1, "duration": 180, "year": 2024, "coverArt": "al-1"},
					},
				},
			}
		case "getAlbum":
			return 200, map[string]any{
				"status": "ok",
				"album": map[string]any{
					"id": "al-1", "name": "Test Album", "artist": "Test Artist", "coverArt": "al-1",
					"song": []map[string]any{
						{"id": "sg-1", "title": "Track One", "album": "Test Album", "artist": "Test Artist", "track": 1, "duration": 180, "suffix": "flac", "coverArt": "al-1"},
					},
				},
			}
		case "star":
			starred = true
			return 200, map[string]any{"status": "ok"}
		case "unstar":
			starred = false
			return 200, map[string]any{"status": "ok"}
		case "getCoverArt":
			return 200, []byte("PNGDATA")
		case "getLyricsBySongId":
			return 200, map[string]any{
				"status": "ok",
				"lyricsList": map[string]any{
					"structuredLyrics": []map[string]any{
						{
							"synced": true,
							"line": []map[string]any{
								{"start": 1500, "value": "Hello world"},
							},
						},
					},
				},
			}
		case "stream":
			return 200, []byte("AUDIOBYTES")
		default:
			return 200, map[string]any{"status": "ok"}
		}
	})

	ctx := context.Background()
	info, err := c.Ping(ctx)
	if err != nil || info.Type != "navidrome" || !info.OpenSubsonic {
		t.Fatalf("Ping = %+v, err=%v", info, err)
	}

	albums, err := c.AlbumList(ctx, 50, 0)
	if err != nil || len(albums) != 1 || albums[0].ID != "al-1" {
		t.Fatalf("AlbumList = %+v, err=%v", albums, err)
	}

	album, err := c.GetAlbum(ctx, "al-1")
	if err != nil || len(album.Songs) != 1 || album.Songs[0].Title != "Track One" {
		t.Fatalf("GetAlbum = %+v, err=%v", album, err)
	}

	if err := c.SetStarred(ctx, "sg-1", true); err != nil || !starred {
		t.Fatalf("SetStarred(true) starred=%v err=%v", starred, err)
	}
	if err := c.SetStarred(ctx, "sg-1", false); err != nil || starred {
		t.Fatalf("SetStarred(false) starred=%v err=%v", starred, err)
	}

	art, _, err := c.GetCoverArt(ctx, "al-1", 512)
	if err != nil || string(art) != "PNGDATA" {
		t.Fatalf("GetCoverArt = %q, err=%v", art, err)
	}

	lrc, synced, err := c.GetLyrics(ctx, "sg-1", "Test Artist", "Track One")
	if err != nil || !synced || !strings.Contains(lrc, "[00:01.50]Hello world") {
		t.Fatalf("GetLyrics = (%q, %v), err=%v", lrc, synced, err)
	}

	resp, err := c.OpenStream(ctx, "sg-1", nil)
	if err != nil {
		t.Fatalf("OpenStream: %v", err)
	}
	resp.Body.Close()
}

func TestOpenStreamRejectsJSONError(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"subsonic-response": map[string]any{
				"status": "failed",
				"error":  map[string]any{"code": 40, "message": "Wrong username or password"},
			},
		})
	}))
	defer srv.Close()

	client, err := NewClient(Config{ServerURL: srv.URL, Username: "u", Password: "p"}, srv.Client())
	if err != nil {
		t.Fatal(err)
	}

	_, err = client.OpenStream(context.Background(), "song1", nil)
	if err == nil {
		t.Fatal("expected OpenStream to fail on JSON error body")
	}
	if !strings.Contains(err.Error(), "Wrong username or password") {
		t.Fatalf("expected error message to contain Subsonic API error, got: %v", err)
	}
}

func TestSanitizeURLError(t *testing.T) {
	rawURL := "http://example.com/rest/ping.view?c=molow&f=json&s=1234salt&t=5678token&u=alice&v=1.16.1"
	origErr := &url.Error{
		Op:  "Get",
		URL: rawURL,
		Err: errors.New("connection refused"),
	}
	sanitized := sanitizeURLError(origErr)
	if strings.Contains(sanitized.Error(), "1234salt") || strings.Contains(sanitized.Error(), "5678token") {
		t.Fatalf("token/salt leaked in sanitized error: %v", sanitized)
	}
	if !strings.Contains(sanitized.Error(), "s=REDACTED") || !strings.Contains(sanitized.Error(), "t=REDACTED") {
		t.Fatalf("expected s=REDACTED and t=REDACTED, got: %v", sanitized)
	}
}

func TestClientBlocksCrossOriginRedirect(t *testing.T) {
	other := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		t.Fatalf("cross-origin redirect target should never be requested: %s", r.URL.String())
	}))
	defer other.Close()

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, other.URL+"/secret", http.StatusFound)
	}))
	defer srv.Close()

	client, err := NewClient(Config{ServerURL: srv.URL, Username: "u", Password: "p"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := client.Ping(context.Background()); err == nil {
		t.Fatal("expected Ping to block cross-origin redirect")
	} else if !strings.Contains(err.Error(), "blocked cross-origin redirect") {
		t.Fatalf("expected blocked cross-origin redirect error, got: %v", err)
	}
}

func TestCreatePlaylistEnforcesPrivateAndOwner(t *testing.T) {
	tests := []struct {
		name           string
		createResp     map[string]any
		playlistsResp  []map[string]any
		updateErr      bool
		wantID         string
		wantOwner      string
		wantUpdateCall bool
		wantUpdateID   string
		wantErr        bool
	}{
		{
			name:           "public true and missing owner triggers updatePlaylist",
			createResp:     map[string]any{"status": "ok", "playlist": map[string]any{"id": "pl-1", "name": "Mix", "public": true}},
			wantID:         "pl-1",
			wantOwner:      "alice",
			wantUpdateCall: true,
			wantUpdateID:   "pl-1",
		},
		{
			name:           "omitted owner and public triggers updatePlaylist",
			createResp:     map[string]any{"status": "ok", "playlist": map[string]any{"id": "pl-2", "name": "Mix"}},
			wantID:         "pl-2",
			wantOwner:      "alice",
			wantUpdateCall: true,
			wantUpdateID:   "pl-2",
		},
		{
			name:           "already private with owner skips updatePlaylist",
			createResp:     map[string]any{"status": "ok", "playlist": map[string]any{"id": "pl-3", "name": "Mix", "owner": "alice", "public": false}},
			wantID:         "pl-3",
			wantOwner:      "alice",
			wantUpdateCall: false,
		},
		{
			name:       "getPlaylists fallback picks authenticated user playlist",
			createResp: map[string]any{"status": "ok"},
			playlistsResp: []map[string]any{
				{"id": "pl-bob", "name": "Mix", "owner": "bob", "public": true},
				{"id": "pl-alice", "name": "Mix", "owner": "alice", "public": true},
			},
			wantID:         "pl-alice",
			wantOwner:      "alice",
			wantUpdateCall: true,
			wantUpdateID:   "pl-alice",
		},
		{
			name:           "updatePlaylist failure returns error",
			createResp:     map[string]any{"status": "ok", "playlist": map[string]any{"id": "pl-4", "name": "Mix", "public": true}},
			updateErr:      true,
			wantUpdateCall: true,
			wantUpdateID:   "pl-4",
			wantErr:        true,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			var (
				updateCalled bool
				updateID     string
				updatePublic string
			)
			_, c := newTestServer(t, func(method string, q map[string][]string, _ *http.Request) (int, any) {
				switch method {
				case "createPlaylist":
					return 200, tc.createResp
				case "getPlaylists":
					return 200, map[string]any{
						"status":    "ok",
						"playlists": map[string]any{"playlist": tc.playlistsResp},
					}
				case "updatePlaylist":
					updateCalled = true
					if len(q["playlistId"]) > 0 {
						updateID = q["playlistId"][0]
					}
					if len(q["public"]) > 0 {
						updatePublic = q["public"][0]
					}
					if tc.updateErr {
						return 200, map[string]any{
							"status": "failed",
							"error":  map[string]any{"code": 50, "message": "not allowed"},
						}
					}
					return 200, map[string]any{"status": "ok"}
				default:
					return 200, map[string]any{"status": "ok"}
				}
			})

			pl, err := c.CreatePlaylist(context.Background(), "Mix", []string{"sg-1"})
			if (err != nil) != tc.wantErr {
				t.Fatalf("CreatePlaylist err = %v, wantErr=%v", err, tc.wantErr)
			}
			if updateCalled != tc.wantUpdateCall {
				t.Fatalf("updatePlaylist called = %v, want %v", updateCalled, tc.wantUpdateCall)
			}
			if tc.wantUpdateCall {
				if updateID != tc.wantUpdateID || updatePublic != "false" {
					t.Fatalf("updatePlaylist = (id=%q, public=%q), want (id=%q, public=\"false\")", updateID, updatePublic, tc.wantUpdateID)
				}
			}
			if tc.wantErr {
				return
			}
			if pl.ID != tc.wantID || pl.Owner != tc.wantOwner {
				t.Fatalf("CreatePlaylist = %+v, want ID=%q Owner=%q", pl, tc.wantID, tc.wantOwner)
			}
			if pl.Public == nil || *pl.Public {
				t.Fatalf("CreatePlaylist Public = %v, want false", pl.Public)
			}
		})
	}
}

func TestClientRecommendationEndpoints(t *testing.T) {
	_, c := newTestServer(t, func(method string, q map[string][]string, _ *http.Request) (int, any) {
		switch method {
		case "getAlbumList2":
			return 200, map[string]any{
				"status": "ok",
				"albumList2": map[string]any{
					"album": []map[string]any{{"id": "al-freq", "name": "Frequent LP", "artist": q["genre"][0]}},
				},
			}
		case "getSimilarSongs":
			return 200, map[string]any{
				"status": "ok",
				"similarSongs": map[string]any{
					"song": []map[string]any{{"id": "sim-song-1", "title": "Song Match", "artist": "Peer", "genre": q["id"][0]}},
				},
			}
		case "getSimilarSongs2":
			return 200, map[string]any{
				"status": "ok",
				"similarSongs2": map[string]any{
					"song": []map[string]any{{"id": "sim-1", "title": "Similar Track", "artist": "Peer"}},
				},
			}
		case "getRandomSongs":
			genre := ""
			if len(q["genre"]) > 0 {
				genre = q["genre"][0]
			}
			return 200, map[string]any{
				"status": "ok",
				"randomSongs": map[string]any{
					"song": []map[string]any{{"id": "rnd-1", "title": "Random Hit", "artist": "Shuffle", "genre": genre}},
				},
			}
		case "getTopSongs":
			return 200, map[string]any{
				"status": "ok",
				"topSongs": map[string]any{
					"song": []map[string]any{{"id": "top-1", "title": "Top Hit", "artist": q["artist"][0]}},
				},
			}
		default:
			return 200, map[string]any{"status": "ok"}
		}
	})

	ctx := context.Background()
	albums, err := c.AlbumListByType(ctx, "byGenre", 10, 0, "Synthwave")
	if err != nil || len(albums) != 1 || albums[0].ID != "al-freq" || albums[0].Artist != "Synthwave" {
		t.Fatalf("AlbumListByType = (%+v, %v)", albums, err)
	}
	simSong, err := c.GetSimilarSongs(ctx, "sg-42", 15)
	if err != nil || len(simSong) != 1 || simSong[0].ID != "sim-song-1" || simSong[0].Genre != "sg-42" {
		t.Fatalf("GetSimilarSongs = (%+v, %v)", simSong, err)
	}
	sim, err := c.GetSimilarSongs2(ctx, "ar-1", 10)
	if err != nil || len(sim) != 1 || sim[0].ID != "sim-1" {
		t.Fatalf("GetSimilarSongs2 = (%+v, %v)", sim, err)
	}
	rnd, err := c.GetRandomSongs(ctx, 10, "Dream Pop")
	if err != nil || len(rnd) != 1 || rnd[0].ID != "rnd-1" || rnd[0].Genre != "Dream Pop" {
		t.Fatalf("GetRandomSongs = (%+v, %v)", rnd, err)
	}
	top, err := c.GetTopSongs(ctx, "Kavinsky", 10)
	if err != nil || len(top) != 1 || top[0].ID != "top-1" || top[0].Artist != "Kavinsky" {
		t.Fatalf("GetTopSongs = (%+v, %v)", top, err)
	}
}
