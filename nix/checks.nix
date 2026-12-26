# Evaluates both modules with every option set and looks at the units.
{
  self,
  nixpkgs,
  pkgs,
}:
let
  inherit (pkgs) lib;
  settings = {
    enable = true;
    modules = [
      "music"
      "video"
    ];
    listen = "127.0.0.1:8421";
    timezone = "Europe/Berlin";
    username = "tester";
    dataDir = "/srv/diary";
    backupDir = "/mnt/backup/diary";
    lastfmKeyFile = "/run/secrets/lastfm";
    fanartKeyFile = "/run/secrets/fanart";
    tmdbTokenFile = "/run/secrets/tmdb";
    environmentFile = "/run/secrets/env";
    environment.EXTRA = "1";
  };
  nixos =
    services:
    (nixpkgs.lib.nixosSystem {
      modules = [
        self.nixosModules.default
        {
          nixpkgs.hostPlatform = pkgs.stdenv.hostPlatform.system;
          system.stateVersion = lib.trivial.release;
          services.musicdiary = services;
        }
      ];
    }).config;
  full = nixos (settings // { openFirewall = true; });
  minimal = nixos { enable = true; };
  # Stands in for Home Manager.
  home =
    (lib.evalModules {
      specialArgs = { inherit pkgs; };
      modules = [
        self.homeManagerModules.default
        {
          options.home.packages = lib.mkOption { type = lib.types.listOf lib.types.package; };
          options.systemd.user.services = lib.mkOption { type = lib.types.attrs; };
          config.services.musicdiary = settings;
        }
      ];
    }).config.systemd.user.services.musicdiary.Service;
in
assert full.networking.firewall.allowedTCPPorts == [ 8421 ];
pkgs.runCommand "musicdiary-modules"
  {
    full = full.systemd.units."musicdiary.service".text;
    minimal = minimal.systemd.units."musicdiary.service".text;
    home = lib.concatStringsSep "\n" (home.Environment ++ home.EnvironmentFile);
    passAsFile = [
      "full"
      "minimal"
      "home"
    ];
  }
  ''
    has() { grep -qF -- "$2" "$1" || { echo "missing: $2"; cat "$1"; exit 1; }; }
    for line in MD_MODULES=music,video MD_LISTEN=127.0.0.1:8421 MD_TZ=Europe/Berlin \
      MD_USER=tester MD_DATA=/srv/diary MD_BACKUPS=/mnt/backup/diary EXTRA=1 /run/secrets/env; do
      has "$fullPath" "$line"
      has "$homePath" "$line"
    done
    has "$fullPath" MD_TMDB_TOKEN_FILE=%d/MD_TMDB_TOKEN
    has "$fullPath" LoadCredential=MD_TMDB_TOKEN:/run/secrets/tmdb
    has "$fullPath" LoadCredential=MD_LASTFM_KEY:/run/secrets/lastfm
    has "$fullPath" LoadCredential=MD_FANART_KEY:/run/secrets/fanart
    has "$fullPath" ReadWritePaths=/mnt/backup/diary
    has "$homePath" MD_TMDB_TOKEN_FILE=/run/secrets/tmdb
    has "$minimalPath" MD_MODULES=music
    ! grep -E 'LoadCredential|_FILE|MD_BACKUPS|MD_TZ' "$minimalPath"
    touch $out
  ''
