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

On first start an API token is printed. More tokens, passwords, users, API keys,
time zones and per-user public profiles (`/u/<username>`) are managed under **Settings**.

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

Environment: `MD_LISTEN`, `MD_DATA`, `MD_TZ`, `MD_USER`, `MD_LASTFM_KEY`, `MD_FANART_KEY`.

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
