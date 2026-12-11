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
  options.services.musicdiary = {
    enable = lib.mkEnableOption "musicdiary as a user service";

    package = lib.mkOption {
      type = lib.types.package;
      default = self.packages.${pkgs.stdenv.hostPlatform.system}.musicdiary;
      defaultText = lib.literalExpression "musicdiary.packages.\${system}.musicdiary";
      description = "The musicdiary package.";
    };

    listen = lib.mkOption {
      type = lib.types.str;
      default = "127.0.0.1:8420";
      example = ":8420";
      description = "Address and port the HTTP server listens on (`MD_LISTEN`).";
    };

    timezone = lib.mkOption {
      type = lib.types.nullOr lib.types.str;
      default = null;
      example = "Europe/Berlin";
      description = ''
        Time zone for days, weeks and the listening clock (`MD_TZ`). Defaults to
        the saved setting or system time zone.
      '';
    };

    username = lib.mkOption {
      type = lib.types.nullOr lib.types.str;
      default = null;
      example = "me";
      description = ''
        Initial username used in ListenBrainz API URLs (`MD_USER`). Only applied
        while the setting is unset in the database.
      '';
    };

    environment = lib.mkOption {
      type = lib.types.attrsOf lib.types.str;
      default = { };
      description = ''
        Additional environment variables for musicdiary. Put secrets such as
        `MD_LASTFM_KEY` and `MD_FANART_KEY` in `environmentFile` or
        `~/.config/musicdiary/env` instead: these end up in the Nix store.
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
          }
          // lib.optionalAttrs (cfg.timezone != null) { MD_TZ = cfg.timezone; }
          // lib.optionalAttrs (cfg.username != null) { MD_USER = cfg.username; }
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
