# Installing musicdiary

## Arch Linux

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

## Nix

The flake provides the `musicdiary` package, an overlay, and modules for NixOS
and Home Manager. Pin a release with `github:carnager/musicdiary/v1.4.0`:

```nix
# flake.nix
inputs.musicdiary.url = "github:carnager/musicdiary";

# NixOS: a system service as user `musicdiary`, data in /var/lib/musicdiary
imports = [ inputs.musicdiary.nixosModules.default ];
services.musicdiary = {
  enable = true;
  modules = [ "music" "video" ];        # default: only music
  listen = "127.0.0.1:8420";
  timezone = "Europe/Berlin";
  username = "me";
  # Files with just the key. Each is optional.
  lastfmKeyFile = "/run/secrets/lastfm-key";
  fanartKeyFile = "/run/secrets/fanart-key";
  tmdbTokenFile = "/run/secrets/tmdb-token";
  backupDir = "/mnt/backup/musicdiary"; # default: backups in dataDir
};

# or Home Manager: a user service, data in ~/.local/share/musicdiary
imports = [ inputs.musicdiary.homeManagerModules.default ];
services.musicdiary = {
  enable = true;
  modules = [ "music" "video" ];
};
```

Both modules share these options and also have `package`, `dataDir`,
`environment` and `environmentFile`. The NixOS module adds `user`, `group` and
`openFirewall`. Everything else, such as the backup schedule and metadata
languages, is set in the web interface. A key you change there wins over the
file.

Create a token for the system service with
`sudo -u musicdiary MD_DATA=/var/lib/musicdiary musicdiary token`.

## Release binaries

Each [release](https://github.com/carnager/musicdiary/releases) includes static
`musicdiary` binaries for `x86_64` and `aarch64` Linux, along with systemd
units and `musicdiary.conf`.

## Command line and environment

CLI helpers (pass `-user <name>` to target a specific user):

```sh
musicdiary token navidrome                  # create a token
musicdiary password 'secret'                # set web password ("" disables in single-user mode)
musicdiary import export.zip                # import a ListenBrainz/Last.fm export file
musicdiary backup                           # write a database backup
musicdiary user list                        # list users
musicdiary user add alice 'secret'          # create a user (add --admin for admin role)
musicdiary user delete alice                # delete a user and their listens
musicdiary user admin alice on              # grant or revoke admin role
```

Environment: `MD_LISTEN`, `MD_DATA`, `MD_BACKUPS`, `MD_MODULES`, `MD_TZ`, `MD_USER`, `MD_LASTFM_KEY`, `MD_FANART_KEY`, `MD_TMDB_TOKEN`.
The three keys can also come from files, for example `MD_TMDB_TOKEN_FILE=/run/secrets/tmdb`.
They only fill settings that are still empty.
