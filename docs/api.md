# APIs

## ListenBrainz API

Clients use `https://your-host/` and a token from **Devices**.

| Endpoint | |
|---|---|
| `GET /1/validate-token` | |
| `POST /1/submit-listens` | `single`, `import`, `playing_now` |
| `POST /1/delete-listen` | |
| `GET /1/user/{user}/listens` | `min_ts`, `max_ts`, `count` |
| `GET /1/user/{user}/listen-count`, `/playing-now` | |
| `POST /1/feedback/recording-feedback` | love (1) / unlove (0); also accepts `artist_name` + `track_name` |
| `GET /1/feedback/user/{user}/get-feedback` | |
| `GET /1/stats/user/{user}/{artists,releases,recordings}` | `range=this_week…all_time` |
| `GET/POST /1/latest-import` | |

## Native API

Authenticate with `Authorization: Token <token>` (or the web session).
Period parameters everywhere: `period=week|month|year|all|day|7d|30d|90d|365d|custom`,
`date=YYYY-MM-DD` (which week/month/year), `from`/`to` for `custom`.

```
GET    /api/me
GET    /api/listens?limit&before&after&period&date&from&to&q&order&artist_id&album_id&track_id
POST   /api/listens                {"artist","track","album","listened_at"} or an array
PATCH  /api/listens                [{"id","listened_at","artist","track","album"}, …] changes the
                                   given fields of all listens or of none
DELETE /api/listens                {"ids":[…]}
PATCH|DELETE /api/listens/{id}
GET    /api/now-playing            POST /api/now-playing
GET    /api/stats/overview         totals, deltas vs previous period, streaks, busiest day
GET    /api/stats/top/{artists|albums|tracks}?limit&offset   with previous rank
GET    /api/stats/timeline?unit=hour|day|week|month|year
GET    /api/stats/clock            weekday × hour heatmap
GET    /api/stats/discoveries      new artists/albums/tracks, discovery rate, stickiness, comebacks
GET    /api/stats/insights         top genres, release decades/years, artist origins
GET    /api/stats/milestones       scrobble milestones (1st, 100th, 1000th, …)
GET    /api/stats/report           full weekly, monthly or yearly listening report
GET    /api/tags/{tag}             artists & albums for a genre/tag
GET    /api/export?format=jsonl|csv|zip  streaming export (supports listen filters; zip adds loved tracks)
GET    /api/artists/{id}  /api/artists/{id}/tracks  /api/albums/{id}  /api/tracks/{id}
GET    /api/albums/{id}/tracklist  track order and lengths from MusicBrainz
POST   /api/{artists|albums}/{id}/refresh
GET    /api/search?q=
GET    /api/loved                  PUT|DELETE /api/tracks/{id}/love
POST   /api/imports/lastfm         {"user","listens","loved","incremental"}
POST   /api/imports/listenbrainz   {"user","token","listens","loved","incremental"}
POST   /api/imports/file           multipart "file"
GET    /api/imports                DELETE /api/imports/{id}
GET    /api/diary                  listens and watches together  ?period&q&kind&order&limit&before
GET    /api/diary/days             one summary for each day      ?period&order&before
GET|PUT /api/settings, GET|POST|DELETE /api/tokens
GET|POST /api/users, PUT|DELETE /api/users/{id}   admin user management
GET|POST /api/backups, GET /api/backups/{name}    admin database backups
GET    /api/relay                  POST /api/relay/test, /api/relay/retry, DELETE /api/relay/queue
GET    /img/{artist|album}/{id}    cached artwork (?v=bg for artist backgrounds)
GET    /u/{user}/badge/{kind}.{svg|png|jpg}  public profile badges (now-playing, recent, top, stats, pill, collage)
GET    /u/{user}/video/badge/{kind}.{svg|png|jpg}  Movies & TV badges (now-watching, recent, top, stats, pill, collage)
GET    /api/video/stats            plays, watch time, streaks and top series for a period
GET    /api/video/report           weekly, monthly or yearly viewing report
```

## Trakt API

This is an experimental subset of the Trakt API. Test with a separate
popcornd configuration. The Trakt API URL is server-wide. Disconnect existing
Trakt accounts before switching URLs so their tokens stay with the original
provider. Use local values for both client settings. For example, when
popcornd and the browser run on the same host, use these integration settings.

```toml
[integrations]
traktApiUrl = "http://127.0.0.1:8421/trakt"
traktClientId = "cinnamon-local"
traktClientSecret = "local-placeholder"
```

Start account linking in Cinnamon, then enter its code under **Movies & TV →
Devices** in the diary. Codes expire in ten minutes. You can revoke
a device on the same page. For remote clients use an HTTPS address accessible
from both the client and the browser. The diary uses the request host and
forwarded protocol to build the verification link.

Pairing gives a device access to history and playback. The **Allow library
sync** checkbox also grants access to the account username and ID, statistics,
watched summaries and personal lists. Existing playback-only devices keep
their previous permissions. Revoke and pair again to change them. Programmatic
approval uses `POST /api/video/devices` with a web session and
`{"user_code":"…","library":true}`. Omitting `library` grants playback and
history access only.

The following paths are relative to `/trakt`. Sync and scrobbling accept a
paired device's bearer token. Music API tokens are separate.

- `POST /oauth/device/code`, `POST /oauth/device/token`, `POST /oauth/token`
- `POST /scrobble/start`, `/scrobble/pause`, `/scrobble/stop`
- `GET /sync/playback` for the latest 100 resume points
- `GET /sync/history`, `/sync/history/movies`, `/sync/history/episodes` with `page` and `limit`
- `POST /sync/history` and `POST /sync/history/remove` for movies, episodes
  and episodes grouped by show and season. Removing a title this way removes
  all its watches. The diary UI can delete individual watches.

**Now watching** starts with `/scrobble/start` and ends with a pause or stop.
Resume points alone never count as live. A stop at 80% or higher records a watch and clears its resume point. Earlier
stops save progress. Repeated completion reports for the same movie or episode
return HTTP 409 until ten minutes after the last report. They keep the first
watch date and time. A new start below 80% followed by a completion more
than 30 seconds later counts as a rewatch even within those ten minutes.
This rule applies only to player scrobbles. Manual entries and imports
keep their own watch times.

With library access enabled, clients can also use the following paths.

- `GET /users/settings` and `GET /users/me/stats`
- `GET /sync/watched/{movies,shows}` and `GET /users/me/watched/{movies,shows}`
- `GET /sync/{watchlist,ratings,collection}` with an optional `/movies`,
  `/shows` or `/episodes` suffix. Collection shows group episodes by season.
- `POST /sync/{watchlist,ratings,collection}` to add items or update ratings.
  Append `/remove` to remove them. Lists and watched summaries accept `page`
  and `limit` on reads.

Recommendations, social features and custom Trakt lists are outside this subset.

## Diary API

The web session API exposes `GET /api/diary?period=month` with optional
`module`, `limit` and `before` (the previous response's `next` cursor).
Modules register routes and a timeline feed in `internal/server/diary.go`.
The shared feed contract is in `internal/diary`. Video owns its tables,
playback rules and device credentials in `internal/video`.

The browser registers built-in modules in `web/static/app.js`. Each declares
its home, navigation and routes in `web/static/music.js` or
`web/static/video.js`. The title and release pages live in
`web/static/video-pages.js`. History pages, selection and the date dialog are
shared in `web/static/entries.js`.
The per-account `home_module` setting accepts an enabled module ID.
`GET /api/video/home` returns the video shelves. `GET /api/video/titles?q=…`
searches the signed-in user's local titles with optional `kind` and `offset`
parameters. Use `kind=movie` or `kind=show` without a query to browse.
`GET /api/video/calendar?month=YYYY-MM` returns the month's releases and
references needing refresh. `GET /api/video/guide/{source}/{id}` resolves
one local reference. `POST /api/video/history?unwatched=1` skips any
previously watched title when logging episodes in bulk.
`GET /api/video/history` exports watches with `format=json|csv` and the
filters `period`, `date`, `from`, `to`, `q`, `kind` and `order`. `PATCH` on the
same path moves a list of `{"id","watched_at"}` and `DELETE` removes
`{"ids":[…]}`. `POST /api/video/finish/{source}/{id}` accepts an optional
`{"watched_at"}`.
`GET /api/video/tracking` returns the TV dashboard. Use
`PUT /api/video/tracking/{source}/{id}` with a `state` of `auto`, `watching`,
`paused`, `completed` or `dropped` on a show or one of its episodes.
`GET` and `PUT /api/video/preferences` read and replace the account's
`auto_calendar` and `auto_watchlist` booleans. Both default to false.
