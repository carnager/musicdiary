self:
{
  config,
  lib,
  pkgs,
  ...
}:
let
  cfg = config.services.musicdiary;
  secrets = lib.filterAttrs (_: file: file != null) {
    MD_LASTFM_KEY = cfg.lastfmKeyFile;
    MD_FANART_KEY = cfg.fanartKeyFile;
    MD_TMDB_TOKEN = cfg.tmdbTokenFile;
  };
in
{
  options.services.musicdiary =
    import ./options.nix {
      inherit self lib pkgs;
      secretType = lib.types.path;
    }
    // {
      enable = lib.mkEnableOption "musicdiary, a self-hosted ListenBrainz-compatible scrobble diary";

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

      backupDir = lib.mkOption {
        type = lib.types.nullOr lib.types.path;
        default = null;
        example = "/mnt/backup/musicdiary";
        description = ''
          Directory for database backups (`MD_BACKUPS`). Defaults to `backups` in
          the data directory. The directory is created for and
          owned by the service user.
        '';
      };

      openFirewall = lib.mkOption {
        type = lib.types.bool;
        default = false;
        description = "Whether to open the port from `listen` in the firewall.";
      };

      environment = lib.mkOption {
        type = lib.types.attrsOf lib.types.str;
        default = { };
        description = ''
          Additional environment variables for musicdiary. They end up in the Nix
          store, so use the options for key files or `environmentFile` for
          secrets.
        '';
      };

      environmentFile = lib.mkOption {
        type = lib.types.nullOr lib.types.path;
        default = null;
        example = "/run/secrets/musicdiary.env";
        description = ''
          File with `NAME=value` lines loaded into musicdiary's environment. They
          override the other options.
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

    networking.firewall.allowedTCPPorts = lib.mkIf cfg.openFirewall [
      (lib.toInt (lib.last (lib.splitString ":" cfg.listen)))
    ];

    systemd.tmpfiles.rules = map (dir: "d '${dir}' 0750 ${cfg.user} ${cfg.group} - -") (
      [ cfg.dataDir ] ++ lib.optional (cfg.backupDir != null) cfg.backupDir
    );

    systemd.services.musicdiary = {
      description = "musicdiary scrobble diary";
      wantedBy = [ "multi-user.target" ];
      wants = [ "network-online.target" ];
      after = [ "network-online.target" ];
      unitConfig.RequiresMountsFor = [
        cfg.dataDir
      ]
      ++ lib.optional (cfg.backupDir != null) cfg.backupDir;
      environment = {
        HOME = cfg.dataDir;
        MD_DATA = cfg.dataDir;
        MD_LISTEN = cfg.listen;
        MD_MODULES = lib.concatStringsSep "," cfg.modules;
      }
      // lib.optionalAttrs (cfg.backupDir != null) { MD_BACKUPS = cfg.backupDir; }
      // lib.mapAttrs' (name: _: lib.nameValuePair "${name}_FILE" "%d/${name}") secrets
      // lib.optionalAttrs (cfg.timezone != null) { MD_TZ = cfg.timezone; }
      // lib.optionalAttrs (cfg.username != null) { MD_USER = cfg.username; }
      // cfg.environment;
      serviceConfig = {
        User = cfg.user;
        Group = cfg.group;
        WorkingDirectory = cfg.dataDir;
        EnvironmentFile = lib.mkIf (cfg.environmentFile != null) cfg.environmentFile;
        # Read by systemd, so the files may belong to root.
        LoadCredential = lib.mapAttrsToList (name: file: "${name}:${toString file}") secrets;
        ExecStart = "${lib.getExe cfg.package} serve";
        Restart = "on-failure";
        RestartSec = 5;
        ReadWritePaths = [ cfg.dataDir ] ++ lib.optional (cfg.backupDir != null) cfg.backupDir;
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
