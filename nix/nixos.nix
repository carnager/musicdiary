self:
{
  config,
  lib,
  pkgs,
  ...
}:
let
  cfg = config.services.musicdiary;
in
{
  options.services.musicdiary = {
    enable = lib.mkEnableOption "musicdiary, a self-hosted ListenBrainz-compatible scrobble diary";

    package = lib.mkOption {
      type = lib.types.package;
      default = self.packages.${pkgs.stdenv.hostPlatform.system}.musicdiary;
      defaultText = lib.literalExpression "musicdiary.packages.\${system}.musicdiary";
      description = "The musicdiary package.";
    };

    user = lib.mkOption {
      type = lib.types.str;
      default = "musicdiary";
      description = "User musicdiary runs as. The user `musicdiary` is created; another must exist.";
    };

    group = lib.mkOption {
      type = lib.types.str;
      default = "musicdiary";
      description = "Group musicdiary runs as. The group `musicdiary` is created.";
    };

    dataDir = lib.mkOption {
      type = lib.types.path;
      default = "/var/lib/musicdiary";
      description = "Directory holding the SQLite database and cached artwork.";
    };

    listen = lib.mkOption {
      type = lib.types.str;
      default = "127.0.0.1:8420";
      example = ":8420";
      description = ''
        Address and port the HTTP server listens on (`MD_LISTEN`). Defaults to
        loopback; put it behind a reverse proxy or set `:8420` for all
        interfaces.
      '';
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
        `MD_LASTFM_KEY` and `MD_FANART_KEY` in `environmentFile` instead: these
        end up in the Nix store.
      '';
    };

    environmentFile = lib.mkOption {
      type = lib.types.nullOr lib.types.path;
      default = null;
      example = "/run/secrets/musicdiary.env";
      description = ''
        File with `NAME=value` lines loaded into musicdiary's environment, for
        secrets such as `MD_LASTFM_KEY` and `MD_FANART_KEY`.
      '';
    };
  };

  config = lib.mkIf cfg.enable {
    environment.systemPackages = [ cfg.package ];

    users.users = lib.mkIf (cfg.user == "musicdiary") {
      musicdiary = {
        isSystemUser = true;
        group = cfg.group;
        home = cfg.dataDir;
      };
    };
    users.groups = lib.mkIf (cfg.group == "musicdiary") { musicdiary = { }; };

    systemd.tmpfiles.rules = [ "d '${cfg.dataDir}' 0750 ${cfg.user} ${cfg.group} - -" ];

    systemd.services.musicdiary = {
      description = "musicdiary scrobble diary";
      wantedBy = [ "multi-user.target" ];
      wants = [ "network-online.target" ];
      after = [ "network-online.target" ];
      environment =
        {
          HOME = cfg.dataDir;
          MD_DATA = cfg.dataDir;
          MD_LISTEN = cfg.listen;
        }
        // lib.optionalAttrs (cfg.timezone != null) { MD_TZ = cfg.timezone; }
        // lib.optionalAttrs (cfg.username != null) { MD_USER = cfg.username; }
        // cfg.environment;
      serviceConfig = {
        User = cfg.user;
        Group = cfg.group;
        WorkingDirectory = cfg.dataDir;
        EnvironmentFile = lib.mkIf (cfg.environmentFile != null) cfg.environmentFile;
        ExecStart = "${lib.getExe cfg.package} serve";
        Restart = "on-failure";
        RestartSec = 5;
        ReadWritePaths = [ cfg.dataDir ];
        NoNewPrivileges = true;
        PrivateTmp = true;
        PrivateDevices = true;
        ProtectSystem = "strict";
        ProtectHome = "read-only";
        ProtectKernelTunables = true;
        ProtectKernelModules = true;
        ProtectControlGroups = true;
        RestrictAddressFamilies = [
          "AF_INET"
          "AF_INET6"
          "AF_UNIX"
        ];
        RestrictNamespaces = true;
        RestrictSUIDSGID = true;
        LockPersonality = true;
      };
    };
  };
}
