{
  lib,
  buildGoModule,
}:
let
  # Bumped with each release tag.
  version = "1.4.0";
in
buildGoModule {
  pname = "musicdiary";
  inherit version;

  src = lib.fileset.toSource {
    root = ./..;
    fileset = lib.fileset.unions [
      ../go.mod
      ../go.sum
      ../main.go
      ../internal
      ../web
      ../packaging/arch/musicdiary.user.service
    ];
  };

  # Changes with go.mod: run `nix build`, take the hash it reports.
  vendorHash = "sha256-s5hYiQQeTLoBm/NNv9V8poIg84oJNhWWTExfmktl5tM=";

  env.CGO_ENABLED = 0;
  ldflags = [
    "-s"
    "-w"
    "-X main.version=${version}"
  ];

  postInstall = ''
    install -Dm644 packaging/arch/musicdiary.user.service $out/lib/systemd/user/musicdiary.service
    substituteInPlace $out/lib/systemd/user/musicdiary.service \
      --replace-fail '/usr/bin/musicdiary' "$out/bin/musicdiary"
  '';

  meta = {
    description = "Self-hosted diary for music, movies and TV shows, compatible with ListenBrainz and Trakt clients";
    homepage = "https://github.com/carnager/mediadiary";
    license = lib.licenses.mit;
    mainProgram = "musicdiary";
    platforms = lib.platforms.linux;
  };
}
