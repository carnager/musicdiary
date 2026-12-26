{
  description = "musicdiary: a self-hosted ListenBrainz-compatible scrobble diary";

  inputs.nixpkgs.url = "github:NixOS/nixpkgs/nixos-unstable";

  outputs =
    { self, nixpkgs }:
    let
      systems = [
        "x86_64-linux"
        "aarch64-linux"
      ];
      forAll = f: nixpkgs.lib.genAttrs systems (system: f nixpkgs.legacyPackages.${system});
    in
    {
      packages = forAll (pkgs: rec {
        musicdiary = pkgs.callPackage ./nix/package.nix { };
        default = musicdiary;
      });

      overlays.default = final: _: { musicdiary = final.callPackage ./nix/package.nix { }; };

      nixosModules.default = import ./nix/nixos.nix self;
      homeManagerModules.default = import ./nix/home-manager.nix self;

      checks = forAll (pkgs: {
        modules = import ./nix/checks.nix { inherit self nixpkgs pkgs; };
      });

      devShells = forAll (pkgs: {
        default = pkgs.mkShell {
          inputsFrom = [ self.packages.${pkgs.stdenv.hostPlatform.system}.musicdiary ];
          packages = [ pkgs.gopls ];
        };
      });

      formatter = forAll (pkgs: pkgs.nixfmt);
    };
}
