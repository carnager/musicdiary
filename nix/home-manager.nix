self:
{
  config,
  lib,
  pkgs,
  ...
}:
let
  cfg = config.services.musicdiary;
  quote = s: ''"${lib.replaceStrings [ "\\" "\"" ] [ "\\\\" "\\\"" ] s}"'';
in
{
  options.services.musicdiary =
    import ./options.nix {
      inherit self lib pkgs;
      secretType = lib.types.str;
    }
    // {
      enable = lib.mkEnableOption "musicdiary as a user service";

      dataDir = lib.mkOption {
        type = lib.types.nullOr lib.types.str;
        default = null;
        example = "/srv/musicdiary";
        description = ''
          Directory holding the SQLite database and cached artwork (`MD_DATA`).
          Defaults to `~/.local/share/musicdiary`.
        '';
      };

      backupDir = lib.mkOption {
        type = lib.types.nullOr lib.types.str;
        default = null;
        example = "/mnt/backup/musicdiary";
        description = ''
          Directory for database backups (`MD_BACKUPS`). Defaults to `backups` in
          the data directory.
        '';
      };

      environment = lib.mkOption {
        type = lib.types.attrsOf lib.types.str;
        default = { };
        description = ''
          Additional environment variables for musicdiary. They end up in the Nix
          store, so use the options for key files, `environmentFile` or
          `~/.config/musicdiary/env` for secrets.
        '';
      };

      environmentFile = lib.mkOption {
        type = lib.types.nullOr lib.types.str;
        default = null;
        description = ''
          File with `NAME=value` lines loaded into musicdiary's environment.
          `~/.config/musicdiary/env` is read in any case, if it exists.
        '';
      };
    };

  config = lib.mkIf cfg.enable {
    home.packages = [ cfg.package ];

    systemd.user.services.musicdiary = {
      Unit = {
        Description = "musicdiary scrobble diary";
        Wants = [ "network-online.target" ];
        After = [ "network-online.target" ];
      };
      Service = {
        Environment = lib.mapAttrsToList (n: v: quote "${n}=${v}") (
          {
            MD_LISTEN = cfg.listen;
            MD_MODULES = lib.concatStringsSep "," cfg.modules;
          }
          // lib.filterAttrs (_: value: value != null) {
            MD_DATA = cfg.dataDir;
            MD_BACKUPS = cfg.backupDir;
            MD_TZ = cfg.timezone;
            MD_USER = cfg.username;
            MD_LASTFM_KEY_FILE = cfg.lastfmKeyFile;
            MD_FANART_KEY_FILE = cfg.fanartKeyFile;
            MD_TMDB_TOKEN_FILE = cfg.tmdbTokenFile;
          }
          // cfg.environment
        );
        EnvironmentFile = [
          "-%h/.config/musicdiary/env"
        ]
        ++ lib.optional (cfg.environmentFile != null) cfg.environmentFile;
        ExecStart = "${lib.getExe cfg.package} serve";
        Restart = "on-failure";
        RestartSec = 5;
      };
      Install.WantedBy = [ "default.target" ];
    };
  };
}
