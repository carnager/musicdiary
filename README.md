# musicdiary

A self-hosted, single-binary replacement for Last.fm: a ListenBrainz-compatible
scrobble server with weekly/monthly/yearly statistics, discovery analysis,
loved tracks and a web interface. Metadata and artwork come from MusicBrainz,
the Cover Art Archive, Deezer, fanart.tv and Wikipedia.

## Run

```sh
go build -o musicdiary .
./musicdiary                      # http://localhost:8420, data in ~/.local/share/musicdiary
./musicdiary -listen :8420 -data /var/lib/musicdiary -tz Europe/Berlin
```

On first start with music enabled an API token is printed. More tokens, passwords, users, API keys,
time zones and per-user public profiles are managed under **Settings**.

CLI helpers (pass `-user <name>` to target a specific user):

```sh
musicdiary token navidrome                  # create a token
musicdiary password 'secret'                # set web password ("" disables in single-user mode)
musicdiary import export.zip                # import a ListenBrainz/Last.fm export file
musicdiary user list                        # list users
musicdiary user add alice 'secret'          # create a user (add --admin for admin role)
musicdiary user delete alice                # delete a user and their listens
musicdiary user admin alice on              # grant or revoke admin role
```

Environment: `MD_LISTEN`, `MD_DATA`, `MD_MODULES`, `MD_TZ`, `MD_USER`, `MD_LASTFM_KEY`, `MD_FANART_KEY`, `MD_TMDB_TOKEN`.

### Metadata languages

Each user can set two independent preferences under **Settings → General**.
Choose a suggested code or type one directly. The interface stays in English.

- **Wikipedia language** selects artist biographies and article links.
  Use the Wikipedia edition code, for example `de`. Missing editions fall
  back to English. Clear the field to use the administrator's default.
  Translations are cached by artist and language for 30 days. Opening an
  older artist record may also require a MusicBrainz lookup for its Wikidata link.
- **TMDB language** controls searches, titles, overviews, artwork and
  episode guides where translations are available. Use a language such as
  `de` or a language and region such as `pt-BR`. Clear it for the original
  English default. This follows [TMDB's language format](https://developer.themoviedb.org/docs/languages).
  Changing the language preserves imported titles and watch history.
  Guides are cached separately by language. Open TV progress or use
  **Calendar → Refresh dates** to populate the new language. Automatic
  calendar refresh picks up the change if you have enabled it.

### Diary modules

Music is enabled by default. Choose the built-in modules at startup with
`-modules` or `MD_MODULES`. You can try both with an isolated database.

```sh
go run . -modules music,video -listen 127.0.0.1:8421 -data "$(mktemp -d)"
```

Use the sidebar switcher to move between [Music](http://127.0.0.1:8421/music)
and [Movies & TV](http://127.0.0.1:8421/video). Each has its own homepage,
navigation and search. On small screens open the menu to switch. Choose
**Settings → General → Default diary** to set which one opens at `/` and
after login. Music is the initial default. Direct links still open the
requested page, including after signing in.

[Combined diary](http://127.0.0.1:8421/diary) shows watches and listens in
date order. With only one module enabled the switcher and combined diary
link are hidden. Use `-modules video` to run only Movies & TV. Disabling a
module preserves its data and the user's preference. Deleting a user removes
their data across all modules.

#### Share your diary

In **Settings → General**, enable sharing for music, Movies & TV, or both.
Save to see and copy each public URL. Anyone can open a public URL without
signing in. Uncheck the corresponding option and save to revoke access.

- `/u/<username>` shows the music profile and excludes watches.
- `/u/<username>/video` shows watched movies and episodes, dates in the
  owner's time zone, and viewing totals. Visitors can search the history,
  browse movies and shows, and select a title to see repeat watches.
  Posters come from the local TMDB cache. Video sharing starts off.
  **Also show what I’m watching now** is a separate opt-in for the live
  title and episode. Playback percentages stay private.

The combined timeline, watchlist, collection, ratings, tracking preferences
and resume points remain account-only. **Set a password before sharing.**
In single-user mode without a password, anyone who can reach the server
has full access to the account, including device pairing.

#### Organize your viewing

- **Now watching** shows the most recent active title on Home, in Watch
  history and in the sidebar. A paired player starts or updates it with
  a Trakt start event. Pause and stop clear it. If the player disconnects
  without sending either, the indicator expires after 90 minutes for an
  episode or three hours for a movie. Progress reflects the last report
  from the player. Imported resume points never count as live playback.
- **Home** features a title from your library. **Continue watching** shows
  resume points. **Up next** suggests the next unwatched episode after
  the one you watched most recently in a series. With a saved TMDB guide,
  this uses aired regular episodes. Otherwise it uses local episodes.
  A series with a resume point stays in Continue watching.
- **TV progress** lists series you have started, watchlisted or explicitly
  marked. With TMDB connected, missing or outdated guides load as shows
  come into view. Progress bars and totals update as air dates arrive.
  Open the first missed episode, including gaps before your latest
  watch. Filter by status or sort by next air date or episodes remaining.
  Totals cover shows marked Watching. They count aired regular episodes
  once, skip undated episodes and subtract partial playback from runtimes.
  A plus sign marks a partial estimate when runtimes are missing.
- Change tracking on the dashboard or a series page. **Automatic** uses
  Planned for unstarted shows and Watching once you start. With a fresh
  guide, an ended or canceled series with all aired episodes watched and
  no upcoming dates becomes Completed. Choose **Watching**, **Paused**,
  **Completed** or **Dropped** to override it. The last three hide the
  show from Continue watching, Up next and the calendar while retaining
  your history and playback positions. Select Automatic to clear an override.
- **Movies** and **TV shows** browse the entire local library. A show gets
  one card across all its episodes. Open a title for its own page, then
  choose a season to see individual episodes. Links refer to a local
  record and require the account that owns it.
- Search at the top of Movies & TV to find titles across history, lists and
  playback positions. This works offline. Choose **Posters** or **List** on
  search and library pages. The browser remembers the layout.
- **Watch history** lets you search by title, episode name or episode number (such
  as `S02E04`), filter by date and media type, and log a watch at a local time.
- **Watchlist**, **Ratings** and **Collection** support manual additions and
  optional TMDB search. Filter by watch status or type and sort by title,
  date or rating. A show counts as watched once you have seen an episode.
- Open a title from any list to change its 1–10 rating, toggle membership,
  correct a watch date, delete an individual watch or log a rewatch.
  **Mark watched** clears resume points. By default your lists stay intact.
  Under **Settings → Movies & TV**, you can turn on automatic removal of
  watched movies from your watchlist. This includes completions from paired
  devices. Imports, date edits and watches dated before the watchlist entry
  leave it in place.
  Logging a watch manually clears an older resume point for that title.
  Backdating a watch preserves a newer rewatch in progress.
  Shows and episodes have separate ratings and watchlist entries. The
  collection tracks movies and individual episodes.
- With TMDB enabled, opening a series loads its season artwork, episode
  names, runtimes and air dates. Use the season button to log unwatched
  episodes at the current time. Already watched episodes are skipped.
  A guide excludes future and undated TMDB episodes from bulk logging.
  Without a guide, the local episode list is still available.
- **Calendar** shows release dates for watchlisted movies and regular
  episodes of shows on your watchlist, in progress or in your history.
  Select **Refresh dates** to request missing or outdated schedules from
  TMDB. Large libraries can take several minutes. You can stop or leave
  the page and resume later. Completed lookups are saved per account.
  To refresh in the background, opt in under **Settings → Movies & TV**.
  The server checks at startup, when you enable the option and hourly
  thereafter. It fetches missing guides and refreshes guides a day old.
  Dates are TMDB's primary movie release and episode air dates, so local
  availability can vary. The account time zone determines today.
- **Statistics** shows plays, distinct titles, repeat plays within the
  selected period, active days, longest streak, top series and viewing
  times in your account time zone. Click a chart bar for that period's history.

#### Connect Cinnamon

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

A stop at 80% or higher records a watch and clears its resume point. Earlier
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

#### Import a Trakt export

With video enabled, open **Movies & TV → Watch history → Import ZIP or JSON** and
select the original Trakt ZIP. The diary reads numbered and unnumbered
history pages, playback positions, watchlist entries, movie/show/episode
ratings and collected movies and episodes. The **Watchlist**, **Ratings**
and **Collection** tabs show the imported lists. Only completed watches
appear on the combined timeline.

The server receives the entire archive. It reads supported entries in memory
and ignores profile, account and social files. Uploads are limited to 32 MiB,
with a 64 MiB total limit for uncompressed supported files. A corrupt page
rolls back the import. Reimporting skips existing entries and preserves local
resume points. A pause older than a completed watch is skipped.

You can also send the raw ZIP or JSON file body to `POST /api/video/import`
using a web session. The response includes new counts by category and the
number skipped. **Export library ZIP** downloads this account's watches,
resume points, watchlist, ratings, collection and explicit show statuses.
Automation preferences stay local to the account. Import the ZIP on another
installation using the same button as a Trakt ZIP. The same size limits
apply. It excludes device tokens, credentials and cached artwork. Imports
merge into existing data, so use an empty account for a clean restore.
**Export history JSON** downloads just watches in this format.

```json
[
  {"movie":{"title":"Arrival","year":2016},"watched_at":"2025-11-07T21:30:00Z"},
  {"show":{"title":"Severance"},"episode":{"season":1,"number":3},"watched_at":"2025-11-08T19:00:00Z"}
]
```

Repeated imports skip the same user, title identity and UTC second. Later
rewatches remain separate. Matching uses the first available IMDb, TMDB,
TVDB or Trakt ID, then title and year. Episodes without IDs use the show,
season and episode number. For display and device changes, the diary also
matches overlapping provider IDs and unambiguous title/year pairs within
your account. Records without a common identifier or with conflicting IDs
can remain separate.

#### TMDB metadata and artwork

Under **Settings → Movies & TV**, an administrator can save a
[TMDB API read access token or API key](https://www.themoviedb.org/settings/api).
Alternatively, set `MD_TMDB_TOKEN` on startup to fill an empty credential.
Remove it from the environment before disabling TMDB permanently in Settings.
The server stores the credential in the local database and never returns it
through the settings API.

**Search TMDB** lets you select a movie or series before logging a watch,
adding it to a list or rating it.
When configured, the server fetches artwork and details as titles come into
view. Select a matched title or poster to see the overview, genres and runtime
when available. TMDB receives searches and media identifiers, including
title/year queries for entries without usable IDs. Imports work offline.
The server caches title and season details for a day, searches and external
ID lookups for seven days and artwork for thirty days under
`<data>/images/tmdb`. Derived guides are cached in the database per account.
Opening the calendar only reads saved dates. Refreshing it sends lookups
for tracked titles to TMDB. Enabling background calendar refresh allows
these lookups even when your browser is closed. Cached guides are excluded
from library exports.

Movies and series use TMDB IDs first, with external IDs or title and year
as fallbacks. For episodes, the diary also uses show, season and episode
numbers. An isolated TMDB episode ID needs a matching entry with those
coordinates in your history, collection or progress. Unresolved entries
retain their original labels.

This product uses the TMDB API but is not endorsed or certified by TMDB.
See [TMDB authentication](https://developer.themoviedb.org/docs/authentication-application),
[finding data](https://developer.themoviedb.org/docs/finding-data) and
[season details](https://developer.themoviedb.org/reference/tv-season-details).

#### Diary API

The web session API exposes `GET /api/diary?period=month` with optional
`module`, `limit` and `before` (the previous response's `next` cursor).
Modules register routes and a timeline feed in `internal/server/diary.go`.
The shared feed contract is in `internal/diary`. Video owns its tables,
playback rules and device credentials in `internal/video`.

The browser registers built-in modules in `web/static/app.js`. Each declares
its home, navigation and routes in `web/static/music.js` or
`web/static/video.js`. The title and release pages live in
`web/static/video-pages.js`. The shared timeline is in `web/static/diary.js`.
The per-account `home_module` setting accepts an enabled module ID.
`GET /api/video/home` returns the video shelves. `GET /api/video/titles?q=…`
searches the signed-in user's local titles with optional `kind` and `offset`
parameters. Use `kind=movie` or `kind=show` without a query to browse.
`GET /api/video/calendar?month=YYYY-MM` returns the month's releases and
references needing refresh. `GET /api/video/guide/{source}/{id}` resolves
one local reference. `POST /api/video/history?unwatched=1` skips any
previously watched title when logging episodes in bulk.
`GET /api/video/tracking` returns the TV dashboard. Use
`PUT /api/video/tracking/{source}/{id}` with a `state` of `auto`, `watching`,
`paused`, `completed` or `dropped` on a show or one of its episodes.
`GET` and `PUT /api/video/preferences` read and replace the account's
`auto_calendar` and `auto_watchlist` booleans. Both default to false.

### Arch Linux

`packaging/arch` builds `musicdiary-git` (`makepkg -si` there). It ships a
system service running as user `musicdiary` with its data in
`/var/lib/musicdiary` and settings in `/etc/musicdiary.conf`:

```sh
systemctl enable --now musicdiary
sudo -u musicdiary MD_DATA=/var/lib/musicdiary musicdiary token
```

and a user service with its data in `~/.local/share/musicdiary` and settings
in `~/.config/musicdiary/env`:

```sh
systemctl --user enable --now musicdiary
```

### Release binaries

Each [release](https://github.com/carnager/musicdiary/releases) includes static
`musicdiary` binaries for `x86_64` and `aarch64` Linux, along with systemd
units and `musicdiary.conf`.

### Nix

The flake provides the `musicdiary` package, an overlay, and modules for NixOS
and Home Manager. Pin a release with `github:carnager/musicdiary/v1.3.0`:

```nix
# flake.nix
inputs.musicdiary.url = "github:carnager/musicdiary";

# NixOS: a system service as user `musicdiary`, data in /var/lib/musicdiary
imports = [ inputs.musicdiary.nixosModules.default ];
services.musicdiary = {
  enable = true;
  listen = "127.0.0.1:8420";
  timezone = "Europe/Berlin";
  username = "me";
  environmentFile = "/run/secrets/musicdiary.env";
};

# or Home Manager: a user service, data in ~/.local/share/musicdiary
imports = [ inputs.musicdiary.homeManagerModules.default ];
services.musicdiary.enable = true;
```

Create a token for the system service with
`sudo -u musicdiary MD_DATA=/var/lib/musicdiary musicdiary token`.

## Scrobbling

Point any client with a custom ListenBrainz URL (Navidrome, Jellyfin, Pano
Scrobbler, Web Scrobbler, multi-scrobbler, mpdscribble, …) at
`https://your-host/` and use a token from Settings.

### Relaying to ListenBrainz

Under **Settings → Relay to ListenBrainz**, enter your ListenBrainz user token
and switch on relaying. Every scrobble and now-playing update that reaches
musicdiary (ListenBrainz API or native API) is then forwarded to
listenbrainz.org, or to another ListenBrainz-compatible server if you set one.
Imports are not relayed. Listens are queued in the database and retried with
backoff, so outages and restarts don't lose them.

Implemented ListenBrainz endpoints:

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
GET    /api/listens?limit&before&after&from&to&order&artist_id&album_id&track_id
POST   /api/listens                {"artist","track","album","listened_at"} or an array
DELETE /api/listens/{id}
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
GET    /api/export?format=jsonl|csv  streaming backup/export (supports listen filters)
GET    /api/artists/{id}  /api/artists/{id}/tracks  /api/albums/{id}  /api/tracks/{id}
POST   /api/{artists|albums}/{id}/refresh
GET    /api/search?q=
GET    /api/loved                  PUT|DELETE /api/tracks/{id}/love
POST   /api/imports/lastfm         {"user","listens","loved","incremental"}
POST   /api/imports/listenbrainz   {"user","token","listens","loved","incremental"}
POST   /api/imports/file           multipart "file"
GET    /api/imports                DELETE /api/imports/{id}
GET|PUT /api/settings, GET|POST|DELETE /api/tokens
GET|POST /api/users, PUT|DELETE /api/users/{id}   admin user management
GET    /api/relay                  POST /api/relay/test, /api/relay/retry, DELETE /api/relay/queue
GET    /img/{artist|album}/{id}    cached artwork (?v=bg for artist backgrounds)
GET    /u/{user}/badge/{kind}.{svg|png|jpg}  public profile badges (now-playing, recent, top, stats, pill, collage)
```

## Imports

* **Last.fm** API (needs an API key): scrobbles and loved tracks, incremental re-runs.
* **ListenBrainz** API: listens and loved feedback; loves of recordings you never
  listened to are resolved through MusicBrainz.
* **Files**: ListenBrainz export ZIP, JSON/JSONL listens, Last.fm CSV exports
  (lastfm.ghan.nl and benjaminbenben formats), Rockbox `.scrobbler.log`.

Imports are idempotent: a listen of the same track within 30 seconds of an
existing one is treated as a duplicate.

## Artist credits

A track like "Janelle Monáe feat. Big Boi" counts for both artists: the credit
string is kept for display, while statistics (top artists, discoveries,
artist pages) count every credited artist. Credits come from the
ListenBrainz/MusicBrainz mapping when available (exact, including join
phrases); otherwise `feat.`/`ft.`/`featuring`/`w/` credits are split, as are
`(feat. X)` / `- feat. X` mentions in track titles. Plain "A & B" names stay
one artist unless MusicBrainz says otherwise. Artist MBIDs merge spelling
variants ("Janelle Monae" / "Janelle Monáe").

## Enrichment

A background worker enriches the most played artists and albums first, and
anything you open in the UI jumps the queue. It respects MusicBrainz' rate limit
(1 request/s), so a large library takes a while to fill in completely. Images are
cached on disk under `<data>/images`.
