# The options that the NixOS and Home Manager modules share.
{
  self,
  lib,
  pkgs,
  secretType,
}:
let
  inherit (lib) mkOption types;
  secret =
    name: variable:
    mkOption {
      type = types.nullOr secretType;
      default = null;
      example = "/run/secrets/${name}";
      description = ''
        File that contains the ${variable} and nothing else. It is only used
        while none is saved in the diary. Later on, change it under
        **Settings**. The file stays out of the Nix store.
      '';
    };
in
{
  package = mkOption {
    type = types.package;
    default = self.packages.${pkgs.stdenv.hostPlatform.system}.musicdiary;
    defaultText = lib.literalExpression "musicdiary.packages.\${system}.musicdiary";
    description = "The musicdiary package.";
  };

  listen = mkOption {
    type = types.str;
    default = "127.0.0.1:8420";
    example = ":8420";
    description = ''
      Address and port the HTTP server listens on (`MD_LISTEN`). Defaults to
      loopback; put it behind a reverse proxy or set `:8420` for all
      interfaces.
    '';
  };

  modules = mkOption {
    type = types.nonEmptyListOf (
      types.enum [
        "music"
        "video"
      ]
    );
    default = [ "music" ];
    example = [
      "music"
      "video"
    ];
    description = ''
      The diaries to enable (`MD_MODULES`): `music`, and `video` for movies and
      TV. A disabled diary keeps its data.
    '';
  };

  timezone = mkOption {
    type = types.nullOr types.str;
    default = null;
    example = "Europe/Berlin";
    description = ''
      Time zone for days, weeks and the listening clock (`MD_TZ`). Defaults to
      the saved setting or system time zone.
    '';
  };

  username = mkOption {
    type = types.nullOr types.str;
    default = null;
    example = "me";
    description = ''
      Initial username used in ListenBrainz API URLs (`MD_USER`). Only applied
      while the setting is unset in the database.
    '';
  };

  lastfmKeyFile = secret "lastfm-key" "Last.fm API key";
  fanartKeyFile = secret "fanart-key" "fanart.tv API key";
  tmdbTokenFile = secret "tmdb-token" "TMDB API read access token or API key";
}
