package server

import (
	"context"
	"encoding/json"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	core "github.com/abjelosevic88/pocket-homelab-core/sdk"
	"github.com/abjelosevic88/pocket-homelab-podcasts/internal/store"
)

// The pocket:records contract (docs/records.md in pocket-homelab-core): a
// reader that only analyses gets the listed fields of the person's own
// shows, played episodes and listening, never show notes, transcripts, feed
// or media addresses, and nothing of anyone else.
func TestRecordsContract(t *testing.T) {
	e := newMoveEnv(t)
	ctx := context.Background()
	for _, tok := range []string{"pcx_alice_records", "pcx_bob_records"} {
		if code, body := e.do(tok, "GET", "/api/v1/auth/me", "", nil); code != 200 {
			t.Fatalf("%s: %d %s", tok, code, body)
		}
	}
	alice, _ := e.s.store.GetUserByEmail(ctx, "alice@example.com")
	bob, _ := e.s.store.GetUserByEmail(ctx, "bob@example.com")
	if alice == nil || bob == nil {
		t.Fatal("people not created")
	}

	show := func(uid int64, kind, title, author string) *store.Podcast {
		p := &store.Podcast{UserID: uid, Kind: kind, Title: title, Author: author, Language: "en", Categories: "Technology, Science",
			Favorite: true, Explicit: false, Description: "SECRET-SHOW-DESCRIPTION about the show",
			FeedURL: "https://feeds.example.com/" + strings.ReplaceAll(title, " ", "-") + "?token=SECRET-FEED-TOKEN", SiteURL: "https://example.com"}
		if err := e.s.store.CreatePodcast(ctx, p); err != nil {
			t.Fatal(err)
		}
		return p
	}
	episode := func(p *store.Podcast, guid, title string, dur int, video bool) *store.Episode {
		ep := &store.Episode{PodcastID: p.ID, GUID: guid, Title: title, Description: "SECRET-SHOW-NOTES of " + title,
			EnclosureURL: "https://media.example.com/" + guid + ".mp3?key=SECRET-MEDIA-KEY", EnclosureType: "audio/mpeg",
			TranscriptURL: "https://media.example.com/" + guid + ".vtt", Duration: dur, PubDate: "2026-11-02T10:00:00Z",
			Season: 2, EpisodeNo: 7, IsVideo: video, Position: -1}
		if _, err := e.s.store.UpsertEpisode(ctx, ep); err != nil {
			t.Fatal(err)
		}
		return ep
	}
	day := func(d string, h int) time.Time {
		tm, _ := time.ParseInLocation("2006-01-02", d, time.Local)
		return tm.Add(time.Duration(h) * time.Hour)
	}
	listen := func(uid int64, ep *store.Episode, pos, sec int, done bool, at time.Time) {
		if _, err := e.s.store.SaveProgressReport(ctx, uid, ep.ID, pos, sec, done, "", at); err != nil {
			t.Fatal(err)
		}
	}

	weekly := show(alice.ID, store.KindRSS, "The Weekly Byte", "Ada and Linus")
	walks := show(alice.ID, store.KindYouTube, "Night Walks", "Mara Lund")
	a1 := episode(weekly, "wb-1", "On naming things", 3600, false)
	a2 := episode(weekly, "wb-2", "Why Tuesday", 2400, false)
	a3 := episode(walks, "nw-1", "A long walk", 1800, true)
	listen(alice.ID, a1, 1800, 1800, false, day("2026-11-20", 8))
	listen(alice.ID, a1, 3600, 1800, true, day("2026-11-21", 8))
	listen(alice.ID, a2, 600, 610, false, day("2026-11-21", 19))
	listen(alice.ID, a3, 900, 900, false, day("2026-11-22", 21))

	bobs := show(bob.ID, store.KindRSS, "Bobcast Private", "Bob")
	b1 := episode(bobs, "bob-1", "Bob only episode", 1200, false)
	listen(bob.ID, b1, 1200, 1200, true, day("2026-11-21", 9))

	code, body := e.do("pcx_alice_records", "GET", core.RecordsPath, "", nil)
	if code != 200 {
		t.Fatalf("records: %d %s", code, body)
	}
	if path := os.Getenv("PODCASTS_RECORDS_FIXTURE"); path != "" {
		if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	var got struct {
		Format   string         `json:"format"`
		Filtered bool           `json:"filtered"`
		Meta     map[string]any `json:"meta"`
		Changes  []struct {
			Kind   string         `json:"kind"`
			ID     string         `json:"id"`
			Record map[string]any `json:"record"`
		} `json:"changes"`
	}
	if err := json.Unmarshal([]byte(body), &got); err != nil {
		t.Fatal(err)
	}
	if got.Format != "pocket-records/1" || !got.Filtered || got.Meta["schema_version"] != "1" || got.Meta["app"] != "pocket-podcasts" {
		t.Fatalf("answer: format %q filtered %v meta %v", got.Format, got.Filtered, got.Meta)
	}
	// every listed field is in the test data
	seen := map[string]map[string]bool{}
	count := map[string]int{}
	for _, c := range got.Changes {
		if seen[c.Kind] == nil {
			seen[c.Kind] = map[string]bool{}
		}
		count[c.Kind]++
		for _, p := range core.RecordPaths(c.Record) {
			seen[c.Kind][p] = true
		}
	}
	for kind, fields := range records.Contract() {
		for _, f := range fields {
			if !seen[kind][f] {
				t.Errorf("%s: listed field %s is in no record", kind, f)
			}
		}
	}
	if count["show"] != 2 || count["episode"] != 3 || count["listen"] != 4 {
		t.Fatalf("counts %v", count)
	}
	// nothing of Bob's, nothing the app keeps private
	for _, bad := range []string{"Bobcast", "Bob only", "SECRET", "token=", "example.com", ".mp3", ".vtt", "user_id", "feed_url", "description"} {
		if strings.Contains(body, bad) {
			t.Errorf("the answer carries %q", bad)
		}
	}
	// a finished listen
	for _, c := range got.Changes {
		if c.Kind == "listen" && c.Record["day"] == "2026-11-21" && c.Record["episode_title"] == "On naming things" {
			if c.Record["finished"] != true || c.Record["minutes"] != 30.0 || c.Record["show_title"] != "The Weekly Byte" {
				t.Errorf("listen %v", c.Record)
			}
		}
		if c.Kind == "listen" && c.Record["day"] == "2026-11-20" && c.Record["finished"] != false {
			t.Errorf("finished the day before it was: %v", c.Record)
		}
	}

	// pocket:records reaches the route and nothing else; move:export does not reach it
	for _, c := range []struct {
		tok, method, path string
		want              int
	}{
		{"pcx_alice_records", "GET", core.RecordsPath, 200},
		{"pcx_alice_records", "GET", "/api/v1/export.json", 403},
		{"pcx_alice_records", "GET", "/api/v1/export.opml", 403},
		{"pcx_alice_records", "GET", core.PortablePath, 403},
		{"pcx_alice_records", "GET", "/api/v1/podcasts", 403},
		{"pcx_alice_records", "GET", "/api/v1/history", 403},
		{"pcx_alice_export", "GET", core.RecordsPath, 403},
		{"pcx_alice_other", "GET", core.RecordsPath, 403},
	} {
		if code, body := e.do(c.tok, c.method, c.path, "", nil); code != c.want {
			t.Errorf("%s %s %s → %d (want %d) %s", c.tok, c.method, c.path, code, c.want, body)
		}
	}

	// the manifest offers the scope
	if err := e.s.registerWithCore(ctx); err != nil {
		t.Fatal(err)
	}
	if !slices.ContainsFunc(e.manifest().Offers, func(o core.Offer) bool { return o.Scope == core.ScopeRecords }) {
		t.Error("the manifest does not offer pocket:records")
	}
}
