package server

import (
	"context"
	"net/http"
	"strconv"
	"strings"
	"time"

	core "github.com/abjelosevic88/pocket-homelab-core/sdk"
	"github.com/abjelosevic88/pocket-homelab-podcasts/internal/store"
)

// records is what a reader that only analyses (Pocket Insights) may read
// through pocket:records (docs/records.md in pocket-homelab-core): the
// shows a person follows, the episodes they played and how long they
// listened each day. Never show notes or descriptions, transcripts, feed or
// media addresses, or files on disk: only the fields listed here leave the app.
var records = &core.Records{
	Schema: "1",
	Meta: func(r *http.Request) (map[string]any, error) {
		return map[string]any{"app": "pocket-podcasts", "version": Version, "exported_at": store.Now()}, nil
	},
	Kinds: []core.RecordKind{
		{Kind: "show", Fields: []string{"id", "title", "kind", "author", "language", "categories[]", "favorite", "explicit",
			"subscribed_at", "episode_count", "unplayed_count"}, List: listShowRecords},
		{Kind: "episode", Fields: []string{"id", "title", "show_id", "show_title", "show_kind", "pub_date", "duration_seconds", "is_video",
			"season", "episode_no", "position_seconds", "listened_seconds", "listened_minutes", "play_count", "last_played_at", "finished", "finished_at"}, List: listEpisodeRecords},
		{Kind: "listen", Fields: []string{"id", "day", "first_at", "last_at", "seconds", "minutes", "episode_id", "episode_title",
			"show_id", "show_title", "show_kind", "duration_seconds", "finished"}, List: listListenRecords},
	},
}

func minutes(sec int64) float64 { return float64((sec*10+30)/60) / 10 }

// finishedOn is the local day an episode was finished ("" = not finished).
func finishedOn(at string) string {
	t, err := time.Parse(time.RFC3339Nano, at)
	if err != nil {
		return ""
	}
	return t.In(time.Local).Format("2006-01-02")
}

func splitList(s string) []string {
	out := []string{}
	for _, p := range strings.Split(s, ",") {
		if p = strings.TrimSpace(p); p != "" {
			out = append(out, p)
		}
	}
	return out
}

// handleRecords serves the records route as the person the request acts for.
func (s *Server) handleRecords(w http.ResponseWriter, r *http.Request) {
	records.Handler()(w, r.WithContext(context.WithValue(r.Context(), serverKey{}, s)))
}

type serverKey struct{}

func recordsServer(r *http.Request) *Server {
	s, _ := r.Context().Value(serverKey{}).(*Server)
	return s
}

func listShowRecords(r *http.Request) (map[string]any, error) {
	s, uid := recordsServer(r), me(r)
	pods, err := s.store.ListPodcasts(r.Context(), uid, "", "", "title")
	if err != nil {
		return nil, err
	}
	out := map[string]any{}
	for _, p := range pods {
		out[strconv.FormatInt(p.ID, 10)] = map[string]any{"id": p.ID, "title": p.Title, "kind": p.Kind, "author": p.Author, "language": p.Language,
			"categories": splitList(p.Categories), "favorite": p.Favorite, "explicit": p.Explicit, "subscribed_at": p.SubscribedAt,
			"episode_count": p.EpisodeCount, "unplayed_count": p.UnplayedCount}
	}
	return out, nil
}

func listEpisodeRecords(r *http.Request) (map[string]any, error) {
	s, uid := recordsServer(r), me(r)
	rows, err := s.store.DB.QueryContext(r.Context(), `SELECT e.id,e.title,p.id,p.title,p.kind,e.pub_date,e.duration,e.is_video,e.season,e.episode_no,
 pr.position,pr.listened,pr.play_count,pr.last_played_at,pr.completed,pr.completed_at
 FROM progress pr JOIN episodes e ON e.id=pr.episode_id JOIN podcasts p ON p.id=e.podcast_id
 WHERE pr.user_id=? AND p.user_id=?`, uid, uid)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]any{}
	for rows.Next() {
		var id, showID, dur, season, epNo, pos, listened, plays int64
		var title, show, kind, pub, last, doneAt string
		var video, done bool
		if err := rows.Scan(&id, &title, &showID, &show, &kind, &pub, &dur, &video, &season, &epNo, &pos, &listened, &plays, &last, &done, &doneAt); err != nil {
			return nil, err
		}
		out[strconv.FormatInt(id, 10)] = map[string]any{"id": id, "title": title, "show_id": showID, "show_title": show, "show_kind": kind,
			"pub_date": pub, "duration_seconds": dur, "is_video": video, "season": season, "episode_no": epNo, "position_seconds": pos,
			"listened_seconds": listened, "listened_minutes": minutes(listened), "play_count": plays, "last_played_at": last,
			"finished": done, "finished_at": doneAt}
	}
	return out, rows.Err()
}

func listListenRecords(r *http.Request) (map[string]any, error) {
	s, uid := recordsServer(r), me(r)
	rows, err := s.store.DB.QueryContext(r.Context(), `SELECT l.id,l.day,l.first_at,l.last_at,l.seconds,e.id,e.title,p.id,p.title,p.kind,e.duration,
 COALESCE(pr.completed,0),COALESCE(pr.completed_at,'')
 FROM listens l JOIN episodes e ON e.id=l.episode_id JOIN podcasts p ON p.id=e.podcast_id
 LEFT JOIN progress pr ON pr.user_id=l.user_id AND pr.episode_id=l.episode_id
 WHERE l.user_id=? AND p.user_id=? AND l.seconds>0`, uid, uid)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]any{}
	for rows.Next() {
		var id, sec, epID, showID, dur int64
		var day, first, last, title, show, kind, doneAt string
		var done bool
		if err := rows.Scan(&id, &day, &first, &last, &sec, &epID, &title, &showID, &show, &kind, &dur, &done, &doneAt); err != nil {
			return nil, err
		}
		out[strconv.FormatInt(id, 10)] = map[string]any{"id": id, "day": day, "first_at": first, "last_at": last, "seconds": sec,
			"minutes": minutes(sec), "episode_id": epID, "episode_title": title, "show_id": showID, "show_title": show, "show_kind": kind,
			"duration_seconds": dur, "finished": done && finishedOn(doneAt) == day}
	}
	return out, rows.Err()
}
