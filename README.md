# mediadiary

A self-hosted diary for music, movies and TV shows. Replaces Last.fm and Trakt
with a single binary and an SQLite file.

- Takes scrobbles from ListenBrainz and Trakt clients
- Imports from Last.fm, ListenBrainz and Trakt
- Statistics, reports, badges, watchlist and release calendar
- Several users, optional public profiles, backups

## Install

- **Arch:** `packaging/arch`
- **Nix:** `github:carnager/mediadiary`, with NixOS and Home Manager modules
- **Other Linux:** [release binaries](https://github.com/carnager/mediadiary/releases)
- **From source:** `go build -o musicdiary .`

Details are in [docs/install.md](docs/install.md).

## Run

```sh
musicdiary                       # music only, http://localhost:8420
musicdiary -modules music,video  # with movies and TV
```

Set a password under **Settings**, then connect your players under **Devices**.

## Jellyfin

The plugin needs Jellyfin 12.

1. Add this repository under **Dashboard → Plugins → Manage Repositories**:
   `https://github.com/carnager/mediadiary/releases/latest/download/jellyfin.json`
2. Install **mediadiary** and restart Jellyfin.
3. Open its settings and connect each user.

## Documentation

[Usage](docs/usage.md) · [Installation](docs/install.md) ·
[APIs](docs/api.md) · [Jellyfin plugin](docs/jellyfin.md)

This product uses the TMDB API but is not endorsed or certified by TMDB.

## License

[MIT](LICENSE)
